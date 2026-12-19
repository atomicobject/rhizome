---
type: EffortNote
id: "EFF-2026-12-19-13-49"
aliases: ["EFF-2026-12-19-13-49"]
name: "Reduce indexing, query, and view latency"
created-at: "2026-12-19T18:49:50Z"
status: active
summary: "Defer unnecessary graph and metadata reads, filter before hydration, and bound work before visible results."
governing-specs: ["[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]","[[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]]","[[docs/specs/technical/experiences|SPEC-0136]]","[[docs/specs/technical/format-neutral-embedded-nodes-and-ao-kb-adoption|SPEC-0133]]"]
---

# Reduce indexing, query, and view latency

## Scope

Reduce work on unchanged and narrowly changed indexes, selective queries, and the first visible screen of large collections. Preserve public API shapes, readiness checks, query coverage, full result access and existing vault contents. Exclude releases and live vault migrations.

## Spec Set (Frozen)

- [[docs/specs/technical/engine-performance-and-quality|SPEC-0089]] (last updated 2026-09-05)
- [[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]] (last updated 2026-12-13)
- [[docs/specs/technical/experiences|SPEC-0136]] (last updated 2026-12-05)
- [[docs/specs/technical/format-neutral-embedded-nodes-and-ao-kb-adoption|SPEC-0133]] (last updated 2026-11-10)

## Stories In Scope (Frozen)

- [[docs/specs/experience/ao-kb-knowledge-site#^SPEC-0135-US4|SPEC-0135-US4]]: Pick a topic and a kind of assertion in the matrix and get the list of exactly those assertions, in a list that says what it holds.
- [[docs/specs/technical/experiences#^SPEC-0136-US5|SPEC-0136-US5]]: A read that a page, the panel, other tabs, and a reload all need executes once per index generation.

## Spec Coverage Checklist

- SPEC-0089 covers bounded index work and repeatable performance evidence. Compare unchanged, timestamp-only and real edits with complete publication.
- SPEC-0133 covers keyed embedded identity. Compare direct and filtered reads including missing and mismatched references.
- SPEC-0135-US4 requires matching counts, ordering and destinations through filtering and expansion. Exercise the installed starter in Chromium.
- SPEC-0136-US5 requires reuse within a generation and fresh results after publication. Check type metadata, query identity and summary invalidation.

## Plan

1. In index discovery and publication, defer attachment and incoming link reads until needed. Preserve recovery on deletions and changed targets. Carry forward proven readiness only for timestamp updates with identical content.
2. In ontology queries and the store, narrow keyed record and folder candidates before loading fields. Restrict sort aggregation to matches where selective. Retain residual checks, limits and fallback paths.
3. Open AO KB records directly. Bound the initial Assertions table and citation reads, with full-list sorting and expansion. Keep collection header requests small, count eligible records in SQL and scope ontology summary reuse to a valid generation.
4. Exercise the changed paths with package tests, disposable fixtures and browser runs. Update owning guidance, run repository gates, review the integrated diff with Astra and merge after CI and review.

### Plan Approval

On 2026-12-19 the user authorized the reported findings in chat with “Fix them all. Neon workers. You oversee. Astra instead of sol at the end. $full-send”. No repository current user was configured.

## Original Intended Delivery

Ship the eight opportunities measured against e05547830 in one reviewed change. Compare actual results for each workload independently.

## Actual Delivered

Integration pending.

## Execution Notes

- 2026-12-19T18:52:21Z — Split implementation across five isolated worktrees. Prepared a baseline with 3,958 assertions, including 3,563 linked to a source.
- 2026-12-19T18:56:31Z — Verified the original build with test-only fixtures. At 1,500 records the typed HTTP query took 62.4 ms and direct access took 3.1 ms. The 4,000-note header returned 989,984 bytes with notes and 1,034 bytes without. The folder query loaded 3,000 field rows for four hits. Saved complete responses for comparisons at and beyond the 5,000-candidate boundary.
- 2026-12-19T18:56:32Z — On a disposable installed KB, Chromium verified 3,958 distinct assertion destinations and 3,563 cited rows. The warm filter reset made zero GraphQL requests. Repeat against the integrated build before closure.
- 2026-12-19T19:20:34Z — Integrated timestamp-only publication and reused the store's checks for pending reconciliation, derived work and readiness. On 300 generated notes with 20 stories each, manual indexing fell from 319 to 75 ms (seven samples per revision). Verified equal persisted graph and ontology results and detection of a same-size edit with restored mtime. The worker separately measured boot catch-up at 265 to 19 ms. Build, make check and focused race tests passed. Repeat with the other changes integrated.
- 2026-12-19T19:25:57Z — Combined discovery, query and web changes with timestamp-only publication. Shared the instance and metadata paths, moved edge capture to Discovery and separated bounded queries from the general SQL compiler to meet the 500-line limit. Eight focused Go package suites passed under the race detector. Four web suites passed 72 tests. The original and revised builds returned byte-identical saved GraphQL results after fixing fixture timestamps, including the 5,001-record and 15,000-item boundary cases.
- 2026-12-19T19:32:58Z — The combined make check passed, including 312 web test files. Graph digests agreed for attachment, in-place watch and both boot fixtures. Next, integrate the installed starter changes and verify the entire build.

### Measurements

Local medians in milliseconds from disposable vaults against e05547830. These workloads overlap. Handler timing excludes browser rendering.

| Workload | Samples per build | Before | After |
| --- | ---: | ---: | ---: |
| Watch one attachment among 4,096 linked notes | 5 | 149.6 | 3.7 |
| Unchanged boot, 2,048 notes with 64 links each | 5 | 1,098 | 116 |
| Ordinary in-place edit among 4,096 notes | 5 | 516 | 399 |
| Touch one of 300 notes with 20 embedded stories each | 7 | 319 | 65 |
| Typed GraphQL lookup among 1,500 records | 9 | 63.8 | 2.3 |
| Folder query, four hits among 1,000 open items | 9 | 22.3 | 1.8 |
| Five open efforts sorted among 5,000 | 9 | 8.25 | 0.35 |
| Collection header HTTP request for 4,000 notes, full to metadata only | 9 | 184 | 2.2 |
| Repeated summary HTTP request for 4,001 notes on a warm test server | 11 | 133 | 0.23 |

The header response went from 989,984 bytes to 1,034 bytes. Repeated summary reads reuse the same generation. In a separate Chromium run, the worker measured a directly linked note's visible body at 340 ms before and 272 ms after. The warm HTTP result applies to the summary alone.

## Deviations

None.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Check whether the focused regression tests cover the expensive work as well as returned results.

## Status

Implementation in progress. Next, integrate and verify each change.
