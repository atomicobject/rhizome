---
type: EffortNote
id: "EFF-2026-12-05-17-15"
aliases: ["EFF-2026-12-05-17-15"]
name: "Remove vault cache and unify coderefs in SQLite"
created-at: "2026-12-05T22:15:00Z"
status: in-progress
plan-approved-by: Drew Colthorp
summary: "Delete pkg/vault/cache, persist occurrence-level code-to-note references in SQLite, harden store-backed note readers, and simplify LiveRuntime/watcher coordination."
governing-specs: ["[[docs/specs/technical/vault-runtime-coordination|SPEC-0104]]","[[docs/specs/technical/agent-start-performance|SPEC-0082]]","[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]"]
---

# Remove vault cache and unify coderefs in SQLite

## Scope

Follow-on to [[docs/efforts/2026-12-05-10-48-serve-reparse-memory|EFF-2026-12-05-10-48]] (PR #213, merged as `002597eba`), which cut unchanged `rzm serve` startup allocations on the 4,244-note APFS vault clone from 27.7 GB to 1.55 GB. Roughly 1.18 GB (~76%) of that remaining 1.55 GB is the vault cache Phase 1 warmup crawl (`pkg/vault/cache`), which reads and caches every note in memory and duplicates indexing, watching, and code-reference scanning.

Outcome:
- Delete `pkg/vault/cache` completely (and dead companion surfaces: `coderefs.Index`, `obsidian.NoteEntriesProvider`, `runtimeview.Snapshot.NoteReader`).
- Persist occurrence-level code-to-note references in SQLite (`doc_links.meta_json`, `code_link_inputs`, `code_ref_files`, schema v82, `anchors.IndexerVersion` v1.19.0) with full parity for anchor-owned and non-anchor `NormalizeCodeRefPatterns` files, plus incremental re-resolution on note create/delete/alias changes and zero scans on unchanged restarts.
- Harden store-backed note readers (`noderead/resolve_paths.go`, `noderead/relation_overlay.go`, `ontology/query/note_path_cache.go`, `operations/{properties,list,graph_doc,file_context}`, `mcp/tool_health.go`, `web/catalog.go`) so removing `NoteEntriesProvider` never falls back to full-vault disk walks or loses alias resolution.
- Simplify `LiveRuntime`, `unifiedSemanticWatcher`, `oneshotruntime`, and `cmd/` by removing cache warmup, recrawl deferral, and forced snapshot recrawls, while preserving macOS kqueue atomic-save detection (`notes/.main.md.tmp` → `notes/main.md`) without regressing hidden-swap-rename zero-churn.
- Satisfy [[docs/specs/technical/vault-runtime-coordination#^SPEC-0104-US9|SPEC-0104-US9]] completely (`0` total note projections, `0` validation runs, `0` coderef scans on unchanged restart) and reconcile specs, subsystem contracts, and documentation.

Exclusions:
- Renaming/moving rewrite scans (`cmd/rename.go`, `cmd/move.go`), explicit on-demand graph file context (`cmd/graph_file_context.go`), and validation orphan block-ID scanning (`pkg/validate/check_orphan_block_ids.go`) continue using `coderefs` directly.
- Persisting full provider projections in SQLite for validation/ontology remains out of scope.

## Spec Set (Frozen)

- [[docs/specs/technical/vault-runtime-coordination|SPEC-0104]] (last updated 2026-11-22)
- [[docs/specs/technical/agent-start-performance|SPEC-0082]] (last updated 2026-10-21)
- [[docs/specs/technical/engine-performance-and-quality|SPEC-0089]] (last updated 2026-09-05)

## Stories In Scope (Frozen)

- [[docs/specs/technical/vault-runtime-coordination#^SPEC-0104-US9|SPEC-0104-US9]]: Starting the runtime on a vault whose notes, code, schema, and configuration are unchanged since the last index reads and hashes sources but re-parses nothing, schedules no full derived work, and runs no validation suite; a one-note save parses only that note.

## Spec Coverage Checklist

- SPEC-0104-US9 AC1 (unchanged startup does zero note projections, zero derived work, zero validation runs, zero coderef scans) → B1, B3, B4; `TestLiveRestartUnchangedVaultDoesZeroStartupRework` asserts 0 total projections with no cache exemption.
- SPEC-0104-US9 AC2–AC5 → preserved across cache removal; verified by bootstrap/indexcore tests and derived-work TLA+ model check.
- SPEC-0104 code-mode note-state policy (line 247) → B3 & B4; operations read disk source and SQLite facts directly with zero stale cache lag; spec text reconciled.
- SPEC-0082 (no process-local note/coderef cache on rich start; sole ownership of coderef extraction in indexing; incremental file-granularity indexing) → B1, B2, B3; store query and agent-surface parity tests.
- SPEC-0089 (measured before/after, behavior preserved, complexity reduced) → B4 clone measurement (target total alloc ≤ 450 MB from 1,545 MB; `Provider.Project` = 0 B; footprint ≤ 110 MB) + full CI.

## Plan

Planned by a 3-seat council (GPT Astra xhigh, Gemini Neon xhigh, Claude Opus xhigh) that converged unanimously on deleting `pkg/vault/cache` completely and unifying code references in SQLite. Neon xhigh workers execute the batches in isolated worktrees; lead integrates on `t3/vault-cache-removal`.

### B1 — SQLite occurrence-level coderefs and relocated utilities (sequential foundation)
- Relocate `SelectionIgnoreDigest` → `pkg/vault/ignore` and `codeDiscoveryFS` → `pkg/vault/coderefs` (keeping temporary wrappers if needed only until B4 deletes `pkg/vault/cache`).
- Schema v82 (`pkg/store`):
  - Add `idx_doc_links_dst_path ON doc_links(dst_kind, dst_path)`.
  - Add `code_link_inputs(src_path TEXT NOT NULL, lookup_key TEXT NOT NULL, PRIMARY KEY(src_path, lookup_key)) WITHOUT ROWID, STRICT` + `idx_code_link_inputs_lookup`.
  - Add `code_ref_files(path TEXT PRIMARY KEY, mtime INTEGER NOT NULL, size INTEGER NOT NULL, content_hash TEXT NOT NULL, indexer_version TEXT NOT NULL, updated_at INTEGER NOT NULL) STRICT` for non-anchor `NormalizeCodeRefPatterns` files.
  - Update `schema_validation_intel.go`, `schema_reset.go`, and centralize `doc_links` + `code_link_inputs` delete/replace helpers across `doc_links.go`, `deletions.go`, `ownership_transition.go`, `code_referrers.go`.
- Store occurrence details (`line`, `kind`, `fragment`, `raw`, `snippet`) in `doc_links.meta_json` (`{"refs":[...]}`), set `lang`, and keep `snippet` as first occurrence; add `IndexedCodeNoteRef` + codec in `pkg/anchors/indexed_context.go`.
- Add `coderefs.ScanFileWithInputs` returning resolved `[]CodeRef` plus normalized candidate lookup keys for all wikilinks, mdlinks, and `@mentions` (resolved or unresolved).
- Single-pass `CodeNoteRefLinker` in `pkg/app/codeintel/doclinker.go` + `pkg/anchors/batch.go` writing `doc_links` + `code_link_inputs`; bump `anchors.IndexerVersion` to `v1.19.0`.
- Non-anchor `code.scan` hash-first sync (`code_ref_files`) + post-note-commit re-resolution of `CodeLinkInputSources(affectedKeys)` in `pkg/app/indexcore/publish.go` (using post-commit note paths and aliases, exposing `AffectedLinkKeys`/`FullLinkRebuild` from `pkg/notemeta`).
- Store read APIs (`pkg/store/code_note_refs.go`): `IndexedCodeNoteRefsForFiles`, `IndexedCodeNoteRefsForNotes`, `IndexedCodeNoteRefCounts`.
- Exit: tests cover multi-occurrence round-trip, note create/delete/alias re-resolution without code reparse, non-anchor `code.scan` parity + `code.enabled: false` cleanup, v81→v82 upgrade backfill, and zero work on unchanged restart.

### B2 — Read consumers, MCP/agent surfaces, and hot-path hardening (parallel with B3 after B1)
- Migrate MCP (`pkg/app/mcp/{config,tool_helpers,tool_context,tool_files,tool_health}.go`), `pkg/app/agentservices/config.go`, `pkg/app/web/handlers.go`, and `pkg/app/operations/{file_context,file_context_indexed_links,file_context_coderefs,context_text,context_vault_text,context_file_text,graph}.go` off `cache.Service` / `coderefs.Index` onto SQLite store coderef queries (`ApplyCodeRefAuthorityBoost` takes `map[string]int`).
- Fix the 4 `NoteEntriesProvider` hot-path/correctness gaps:
  - `pkg/ontology/noderead/resolve_paths.go`: add `CurrentNoteMetadataPaths` to `ReadStore` and use SQLite when available.
  - `pkg/ontology/noderead/relation_overlay.go`: pre-filter inbound `NeighborScopeSubtree` candidates with `GraphDocBacklinksForPath` + overlay-touched paths.
  - `pkg/ontology/query/note_path_cache.go`: skip redundant `GetNotesList` disk walk when `Store != nil` with standard disk `*obsidian.Note`.
  - `pkg/app/operations/{properties,properties_projection,list,graph_doc,file_context}.go` & `pkg/app/mcp/tool_health.go`: remove `NoteEntriesProvider` branches; use `Store.CurrentNoteAliases` + `Store.CurrentNoteMetadataPaths`; prefer store-backed properties. Switch `pkg/app/web/catalog.go:238` to `ProjectCached`.
- Remove `cache.Service` / `NoteEntriesProvider` from `pkg/app/web/{server,ontology,files}.go`, `pkg/notemeta/{index,projection_loader,source_capture,source_loader}.go`, `pkg/graph/graph_snapshot.go`, `pkg/search/retrieval/graph.go`, `pkg/vault/health/broken_links.go`.
- Exit: counting-reader tests prove zero `GetNotesList` walks with store and bounded inbound relation reads; MCP/operations parity tests pass; save-then-read returns fresh disk bytes.

### B3 — LiveRuntime, watcher, `oneshotruntime`, and `cmd/` simplification (parallel with B2 after B1)
- Remove `LiveRuntime.cache`, `Cache()`, `SkipCacheWarmup`, Phase 1 cache init/subscription/warmup worker, `refreshCacheFromNoteHashDiff`, `filterCacheDrainedPaths`, `observeRecrawls`, `deferResync`, `seenRecrawls`, `awaitedRecrawl`, `coldInitialWarmup`, `cache.HasPendingWork`, `MarkStale`, and `MarkDirty` in `prepareSync`.
- Replace `cache.DirtyKind` with unexported `watchDirtyKind` in `pkg/app/bootstrap` (preserving JSON string values in `live_health.go`); shrink `SelectionPolicy` to a private admit closure.
- Batch-failure recovery retains `resync=true` directly via `w.retainInputs(nil, true, ...)`; stale watchhub events wake the watcher directly.
- Handle macOS kqueue atomic saves (`notes/.main.md.tmp` → `notes/main.md`) via `pendingAtomicParentDirs` (non-recursive `os.ReadDir` compared against SQLite `notes`/`files`/`code_ref_files`), preserving zero-churn on hidden swap renames.
- Remove `NoteStateCacheSnapshot`, `ReadinessNoteCache`, `RuntimeCapabilityCodeRefDiscovery`, `WaitForNoteCache`, `cacheForPlan`, and `resyncCache` in `pkg/app/oneshotruntime` and `cmd/{runtime_helpers,one_shot_runtime,serve_agent_op_hooks}.go`, preserving exact `agentOperationIntelStorePolicyForPlan` per operation (pinned with table test).
- Remove `runtimeview.Snapshot.NoteReader` and `pkg/app/cli/serve/run.go` cache wiring; update `TestLiveRestartUnchangedVaultDoesZeroStartupRework` to assert `0` total note projections with no cache exemption.
- Exit: `go test -race ./pkg/app/bootstrap/... ./pkg/app/oneshotruntime/... ./cmd/... ./pkg/app/cli/serve/...` passes; kqueue atomic-save and hidden-swap tests both pass; derived-work TLA+ check passes.

### B4 — Delete `pkg/vault/cache`, update build/tests/docs/specs, measure, review, and merge
- Delete `pkg/vault/cache/`, `pkg/vault/coderefs/index.go` (+ tests), `pkg/vault/obsidian/note_entries.go` (if dead), and update `Makefile`, `pkg/noteformat/architecture_test.go`, `pkg/app/indexing/unified_*_equivalence_test.go`.
- Reconcile `docs/specs/technical/vault-runtime-coordination.md` (line 247 + US9 AC1), `docs/reference/subsystems/{vault-runtime,indexing}.md`, coderefs/runtime guides, package `CONTEXT.md` files, and link-safe cleanup of obsolete vault-cache notes.
- Run `make check`, `.agents/skills/derived-work-verification/check --coverage` (and `--deep`/`--resync` if covered files changed), and APFS 4,244-note clone before/after measurements (target: ≤ 450 MB total alloc, 0 B `Provider.Project`, ≤ 110 MB footprint, ≤ 5 s idle).
- Council + Sol-loop review rounds, effort close (`--satisfy SPEC-0104-US9`), PR creation, CI + Greptile verification, and squash-merge under `/full-send`.

## Plan Approval

- plan-approved-by:: Drew Colthorp, 2026-12-05, in chat: `"/full-send this. After merge, proceed to the vault cache cleanup and whatever is necessary to do that well, and have things end up clean and fast. I'm hoping this simplifies and improves the code and architecture, in addition to perf wins. Council as needed"`. Approved scope: deleting `pkg/vault/cache` and executing the council-designed plan (B1–B4) through verification, review, effort closure, and squash-merge under `full send`.

## Original Intended Delivery

Delete `pkg/vault/cache` completely, persist occurrence-level code-to-note references in SQLite with full scope and note-change parity, eliminate hidden full-vault disk walks in note readers, simplify `LiveRuntime`/watcher/`oneshotruntime`, cut unchanged `rzm serve` startup allocations to ≤ 450 MB with zero note projections, and satisfy `SPEC-0104-US9`.

## Actual Delivered

Pending execution.

## Execution Notes

- 2026-12-05T22:15:00Z — Opened effort on `t3/vault-cache-removal` (from `origin/main` `002597eba`) after 3-seat planning council (Astra xhigh, Neon xhigh, Opus xhigh) unanimously converged on 100% `pkg/vault/cache` deletion + SQLite coderef unification. Starting Batch 1 (sequential foundation) with a Neon xhigh worktree worker.

## Deviations

None yet.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

None yet.

## Status

In progress. Next step: execute Batch 1 (SQLite occurrence-level coderefs, `code_link_inputs`, `code_ref_files`, relocated utilities).
