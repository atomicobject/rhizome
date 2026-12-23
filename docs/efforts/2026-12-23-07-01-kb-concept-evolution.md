---
type: EffortNote
id: "EFF-2026-12-23-07-01"
aliases: ["EFF-2026-12-23-07-01"]
name: "Review evolving KB concepts against evidence"
created-at: "2026-12-23T12:01:34Z"
status: complete
summary: "Keep Concept boundaries, evidence and downstream accounts coherent as knowledge changes."
governing-specs: ["[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]"]
closed-at: "2026-12-23T14:41:51Z"
pull-requests: ["#353"]
---

# Review evolving KB concepts against evidence

## Scope

Review Concept boundaries during ingest and curation. Use existing graph reads and writers. Exclude schema, inquiry, Area behavior, publishing and live vaults. See the [investigation](2026-12-23-07-01-kb-concept-evolution/materials/design.md).

## Spec Set (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-21)

## Stories In Scope (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US4|SPEC-0144-US4]]: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 modeling + 5 spine GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent `kb` router skill proven via live Neon + Sol evals and efficiency benchmarks.

## Spec Coverage Checklist

US4 skill slice only. Exercise Concept proposals, role selection, approval, cross-layer impact and verification in disposable installs. Existing graph and model contracts stay unchanged.

## Plan

1. Combine the related Area and inquiry changes for integration checks outside this checkout. Keep their edits out of this branch.
2. Teach ingest and scoped curation to recognize meaningful distinctions, propose a change map and verify approved transfers. Use selective independent reads and one writer. Include an adaptable code-mode example.
3. Exercise installed guidance with the [protocol](2026-12-23-07-01-kb-concept-evolution/materials/protocol.md), run the replay, scoped gates and local review. Report coverage and unresolved gaps separately.

### Retrieval and verification extension

Use the inquiry team's shared evidence readers. Add a small, composable set of read-only, internal code-mode functions and commands. Bound discovery and impact by the requested concepts and links. Compare normalized before and after records with the proposed changes. Include coverage and unresolved evidence. Keep Concept judgments and approval with the coordinator. Preserve the existing schema, area behavior and inquiry ownership.

Verify missing and ambiguous records, capped reads, out-of-scope records, intentional transfers and unexpected losses on disposable installs. Compare the earlier example and new entry point on the saved engagement data. Count operations and inspect the facts retrieved. Do not accept speed at the expense of evidence.

## Plan Approval

Drew approved the design.md local plan in chat on 2026-12-23. “Approve the local plan and verification”. Current user validation returned missing_current_user. No identity field set.

Drew clarified the scope after the engagement replay on 2026-12-23. “Fix the weaknesses I meant”. Keep the work local and preserve the existing schema and approval boundaries.

Drew approved the local optimization proposal on 2026-12-23 with “Do it”. This covers Concept discovery, impact, evidence reconciliation and post-change verification with reusable code-mode functions and commands.

Drew authorized publication and squash merge of this branch with “Full send” on 2026-12-23, subject to the repository gates. Other efforts and live vaults remain outside this authorization.

## Original Intended Delivery

A maintainer can distinguish alias, subtype and independent identity, trace dependent records and keep historical accounts intact.

## Actual Delivered

Local guidance, four read-only commands, composable code-mode helpers, comparison tests and a replayable diagnostic. One writer owns snapshots and edits. Additional readers are for consequential ambiguity or impact across domains. See the [Orchard pilot](2026-12-23-07-01-kb-concept-evolution/materials/protocol.md) for observed outcomes and limitations.

## Execution Notes

- 2026-12-23T12:01:34Z Opened the approved slice. Main is 426e712a6. Area is 953e5f7d0. Inquiry remains uncommitted on 6cf68b634.

- 2026-12-23T12:15:00Z Verified the installed membership example against missing, duplicate, capped and transferred links. Ran make build, init and init --check via the probe, and the skill validator. Ran python3 with the materials probe.py against bin/darwin/rzm and a disposable combined build with Area 0605703b2 and the inquiry edits. Both passed.
- 2026-12-23T12:15:05Z BASE_REF=origin/main make check-changed passed, including starter scripts and repository content. I interrupted the first stalled readerclient run in TestE2ERelayIdentityGuardsAndRevocationAtDelivery. The retry passed, with cached packages on the final run. Both ./scripts/rzm validate and ./scripts/rzm validate frozen-scope-drift passed.

- 2026-12-23T12:23:29Z Replayed the installed example after review on the branch and combined install. A Concept with no Markdown members exposed its YAML attribute. Reassigning the owner moved the reference. Repeated make build, BASE_REF=origin/main make check-changed, ./scripts/rzm validate and ./scripts/rzm validate frozen-scope-drift successfully. The second Sol review approved both fixes before Drew requested Astra for future reviews.

- 2026-12-23T13:00:00Z Follow-up to the engagement replay. Clarified specific permission for Concept edits, unsupported attribution and dates, and separation of agreed outcomes from proposed methods. Added a dispatch case and repeated the historical replay on private copies. No client records in this branch.

- 2026-12-23T13:17:24Z Installed dispatch exercise with Opus 5.6 high. Indexed readback showed only the approved alias, a proposed barcode reader, one named owner and an unassigned anonymous commitment in Markdown. An unsigned, undated “Done” left the follow-up open. The dated receipt then closed it through a resolves link on September 4, preserving September 2 as the send date. All 21 quote checks passed. The writer accepted a separate decision without unsupported metadata and emitted DECISION_PROFILE_INCOMPLETE. After A1, make build, the installed probe, skill validation, BASE_REF=426e712a6 make check-changed (including starter scripts and content, some Go packages cached), ./scripts/rzm validate and ./scripts/rzm validate frozen-scope-drift passed.

- 2026-12-23T13:37:30Z The first revised solo replay correctly separated approval and method in the model. One Assertion headline still omitted its proposal status. Added an explicit example and a title-only handoff check. Repeated make build, the installed probe, BASE_REF=426e712a6 make check-changed, ./scripts/rzm validate and ./scripts/rzm validate frozen-scope-drift successfully. Some Go packages were cached.

- 2026-12-23T13:40:00Z Both post-fix historical runs preserved Concept files and the anonymous commitment without a guessed owner. They kept the proposed grading method outside the approved decision and pilot check. The final solo rerun on the same first checkpoint labeled the proposal in the headline. No new quote failures. This was a targeted replay without semantic search, not a measurement of efficiency or a guarantee across runs.

- 2026-12-23T13:44:01Z The inquiry implementation is still uncommitted on its branch. Used an unchanged dependency snapshot of evidence.mjs and its three read entry points for this local slice. Drop the snapshot when integrating upstream and rerun the installed checks.

- 2026-12-23T14:12:00Z Verified the installed review with make build and the Orchard probe, then ran the probe with --with-areas on a disposable combined build. Automatic Area evolution preserved the Concept. Repeating the change preserved its Area file. Editing the definition prompted review of the child and parent. Installed tests caught the missing focus evidence and withheld the differently tagged raw Markdown attachment.

- 2026-12-23T14:12:10Z Compared four disposable installs of the same final engagement checkpoint. The base engine was 170e490ac. The two intermediate builds used eba9cce02 for Areas. Rechecked the complete stack with Area feb9b2ddf and pending inquiry on 6cf68b634, evidence.mjs SHA-256 prefix 149cbb4921ed. The 1,525 files under the seven compared content directories were byte identical. The three automatic maps agreed on 19 Areas and 1,276 claims. Both inquiry builds returned identical passages for the two selected records. These are compatibility checks. The two upstream changes advanced between builds.

- 2026-12-23T14:12:15Z On five Concepts the prior example returned 54 distinct Assertions. Its mixed inbound list was capped for four. The new snapshot matched all 127 distinct Assertions and 34 Concept-to-model memberships in the uncapped reference, including all nine Assertions shared by one selected pair. The new read used six ontology queries in one CLI process vs five in five processes. Three alternating local runs on the combined install before the last attachment checks had median elapsed times of 0.78 s and 1.35 s respectively. Snapshot JSON grew from 9,510 to 103,986 bytes. The installed review excerpt used 10 queries and 6,572 bytes, with the selection and omissions visible. The first draft traced each record and used 54 queries. The new first pass reads passages. A separate contested-evidence check exercises the deeper trace. No semantic search or measurement of human effort.

- 2026-12-23T14:19:00Z The installed probe passed on both the local and combined binaries with missing evidence on the opposing claim. Repeated the four-install compatibility checks, private snapshot membership comparisons and deep trace. make build, init and init --check in the probe, all 15 stewardship tests, skill validation, BASE_REF=426e712a6 make check-changed (including starter scripts and content), ./scripts/rzm validate and ./scripts/rzm validate frozen-scope-drift passed. Some Go packages were cached. The last evidence check was added while the Go tests were underway and was exercised separately on both installed binaries.

- 2026-12-23T14:25:00Z Opus 5.6 high used the installed survey, snapshot, comparison and trace on two later meetings in a private disposable fork. One definition and its timestamp changed under narrow permission. The agent added 17 Assertions, updated two, and refreshed six Areas and three Neighborhoods. All 24 additional quotes verified. The 815 unsupported historical locators remained. The plan file was saved after edits. Compared the diff directly with the permission and moved the plan example before editing. The decision, grading suggestion and unrun pilot stayed distinct. Automatic Neighborhood assignment required embeddings. The high-level KB check required trust. Neither was enabled. An inherited generated section still omitted all new IDs. Added a prompt to flag stale generated sections without manually rewriting them.

- 2026-12-23T14:25:40Z Automatic Areas landed on main at 6284161a5. Applied the local change to an archive of that commit and combined it with the pending inquiry edits (evidence.mjs SHA-256 prefix 09157d21056a). A display change in that reader made four existing replacement links appear missing. Added the reverse links to the existing citation query and tested both preservation and actual loss. Fresh installs passed the Orchard integration probe. Comparing the same saved engagement snapshot against the archived replay output now matches, with 27 summary and artifact paths to inspect, nine with changed summary dates. The reader checked selected passages and rollout wording. No full semantic review of all 27 paths. The external replay data remains private.

- 2026-12-23T14:26:50Z Compatibility fix passed all 16 stewardship tests, make build, BASE_REF=426e712a6 make check-changed, both validation commands, and the installed replay on the branch and combined build. Exercised the final installed shell sequence with a saved plan on a disposable Concept. It reported differs before the edit and matches plan afterward. The isolated stewardship patch applies to 6284161a5 with the dependency kept separate.

- 2026-12-23T14:38:00Z Rebased onto 6284161a5 after automatic Areas landed. The rebased skill edits and new Concept guide matched the tested integration patch. Scoped this effort to the Concept review portion of US4. The wider story retains its existing status.

- 2026-12-23T14:41:40Z On the rebased branch with isolated inquiry inputs (evidence.mjs SHA-256 prefix 9b533bee9768), make build, the installed Orchard probe with automatic Areas, 16 stewardship tests, BASE_REF=origin/main make check-changed, repository validation and frozen-scope-drift passed. The branch drift report read Git but its graph call timed out. The closure-drift-pack query independently resolved the frozen spec and story. Confirmed the story is ready in source and no human-only checks are owed. Added the changelog entry and the Concept review contract in US4.

- 2026-12-23T16:16:22Z Integrated the published inquiry readers from #352. The shared trace now reports missing links by record and checks all three fields of direct claims. The probe caught a duplicated warning attributed to both the decision and its challenger. The revised comparison identifies only the challenger and checks subjects and objects separately only on nested responses. The scope test allows reading Connections text while guarding against full note reads. All 16 stewardship tests and the installed Orchard probe with automatic Areas passed. The private replay matched its saved plan with 27 paths to revisit and no unexpected fields. All three selected passages resolved and the absent ID stayed unresolved.

- 2026-12-23T16:31:20Z Reproduced both findings from PR #353 against the installed CLI. A missing locator behind an evidence-only decision returned complete. A changed Assertion confidence returned unchanged. Reconciliation now follows one hop through the resolved evidence links for substantive claims without a source. The snapshot selects confidence and attestation on both directions of Markdown membership. The installed replay rejects missing locators, changed source text and unexpected field changes, and accepts a valid passage by ID or filename and the planned metadata edits. A separate 13-reference check named the unchecked citation and returned incomplete at the limit of 12.

- 2026-12-23T16:37:12Z The independent parent comparison on 8245ee653 passed with notes. The verifier ran the installed guide, checked that an upgrade preserved authored files and detected deletion in a 264-member Concept. A relay test timed out in its broad run and passed alone. Follow-up changes require approval for splits suggested by Neighborhood triage, find shorter aliases for proposed names without embeddings, and track sensitivity and products on claims and Assertions. The installed replay detected lost frontmatter dissent and changed Connections text. A separate disposable check confirmed both scope fields on a YAML claim. Assertion narrative and other frontmatter links still require manual inspection.

- 2026-12-23T16:43:50Z After #352 landed, #353 retargeted to main automatically. The old and new base trees were identical, as were the two branch trees. The independent install confirmed all previous fixes but found a frontmatter replacement could disappear while the Assertion remained superseded. Reproduced an unchanged verdict after retargeting the link. Added both supersession fields to the snapshot and comparison. The installed probe now distinguishes unchanged, redirected and lost links. All 17 focused tests passed.

## Review Ledger

| Round | Reviewer | Verdict | Open findings | Head |
| --- | --- | --- | --- | --- |
| sol-loop 1 | GPT-6.2 Sol | Changes | S1 add incoming YAML references to the read and replay. S2 check short rule titles independently of conditions. Both accepted. | 426e712a6 + local diff |
| sol-loop 2 | GPT-6.2 Sol | Approved | S1 and S2 resolved. | 426e712a6 + revised local diff |
| Astra 1 | GPT-6.3 Astra | Changes | A1 accepted. Preserve unknown decision metadata and disclose the warning. | 426e712a6 + local diff |
| Astra 2 | GPT-6.3 Astra | Approved | A1 resolved. | 426e712a6 + revised local diff |
| Astra 3 | GPT-6.3 Astra | Approved | Standalone proposal headline clarification. | 426e712a6 + final guidance |
| Reads 1 | GPT-6.3 Astra | Changes | Accepted product filtering of raw text, multiline registries, field-specific owner checks and missing focus endpoints. Combined scope discovery for the example. | 426e712a6 + scripts |
| Reads 2 | GPT-6.3 Astra | Changes | Accepted indented registry and attachment keys and unsupported substantive decisions. Cross-check both YAML readers before returning raw Markdown and flag missing support. | 426e712a6 + revised scripts |
| Reads 3 | GPT-6.3 Astra | Changes | Confirmed both fixes. Accepted the missing evidence on an incoming challenge. Batch the support checks for the focal claim, related claims, challenges and responses. | 426e712a6 + attachment checks |
| Reads 4 | GPT-6.3 Astra | Approved | Confirmed the missing challenge support case and no remaining material blocker. | 426e712a6 + final scripts |
| Reads 5 | GPT-6.3 Astra | Approved | Verified direct replacement history and generated-text guidance. The example sequencing clarification was checked separately on the installed skill. | 426e712a6 + compatibility fix |
| Integration | GPT-6.3 Astra | Approved | Verified scoped refusal guidance, gap attribution and batched response checks against #352. | 18fa38e5e |
| PR review | Greptile | Changes | Accepted both findings about supporting quotes and Markdown certainty fields. | 8245ee653 |
| PR fixes 1 | GPT-6.3 Astra | Changes | Confirmed both fixes for IDs and found the filename case. Reproduced it and resolved the indexed endpoint before reading support. | 36e2fa44e + local fixes |
| PR fixes 2 | GPT-6.3 Astra | Approved | Verified endpoint resolution and certainty comparisons. | 36e2fa44e + revised fixes |
| Installed comparison | Claude Opus 5.6 | Pass with notes | Followed up on split permission, short aliases and limits of field checks. | 8245ee653 |
| Follow-up review | GPT-6.3 Astra | Approved | Checked the additional fields, word search and approval guidance. | 23c771bf9 + local changes |
| Second installed comparison | Claude Opus 5.6 | Pass with notes | Confirmed 38 installed checks. Flagged the missing frontmatter replacement links. | fc1febd87, identical tree to 4cb9fb367 |
| History follow-up | GPT-6.3 Astra | Approved | Verified both frontmatter directions and the new regression cases. | 4cb9fb367 + final fix |

## Deviations

Used an Orchard pilot for the local decision. A subsequent two-checkpoint engagement replay exposed the authority gaps above. The larger protocol remains a research design. Both sibling changes were unmerged at first. Initial integration used an archive of main with automatic Areas and an isolated copy of pending inquiry. The final replay used the published dependency.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Check effective graph membership after changes to frontmatter.

## Status

The Concept review slice passed local verification, independent Astra review and the combined replay. The wider US4 story remains ready. The next longitudinal evaluation should check whether an unprompted writer saves the plan before editing. Automatic Neighborhood assignment and refreshing legacy generated text remain outside this slice.
