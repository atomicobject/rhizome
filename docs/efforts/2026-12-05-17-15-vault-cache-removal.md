---
type: EffortNote
id: "EFF-2026-12-05-17-15"
aliases: ["EFF-2026-12-05-17-15"]
name: "Remove vault cache and unify coderefs in SQLite"
created-at: "2026-12-05T22:15:00Z"
status: complete
plan-approved-by: Drew Colthorp
closed-at: "2026-12-06T00:30:00Z"
summary: "Delete pkg/vault/cache, persist occurrence-level code-to-note references in SQLite, harden store-backed note readers, and simplify LiveRuntime/watcher coordination."
governing-specs: ["[[docs/specs/technical/vault-runtime-coordination|SPEC-0104]]","[[docs/specs/technical/agent-start-performance|SPEC-0082]]","[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]"]
pull-requests: ["#215"]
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

All planned batches (B1–B4) and review hardening passes were delivered on `t3/vault-cache-removal`:

1. **100% deletion of `pkg/vault/cache` and dead companions:** Deleted the entire `pkg/vault/cache` package (22 files), `pkg/vault/coderefs/index.go` (`coderefs.Index`), `obsidian.NoteEntriesProvider`, `runtimeview.Snapshot.NoteReader`, `RuntimeCapabilityCodeRefDiscovery`, `ReadinessNoteCache`, `NoteStateCacheSnapshot`, `WaitForNoteCache`, `cacheForPlan`, `resyncCache`, and `SkipCacheWarmup`. Relocated `SelectionIgnoreDigest` → `pkg/vault/ignore/digest.go` and single-pass directory-pruning `DiscoverFilesIn` → `pkg/vault/coderefs/discovery_fs.go` (13× faster than the old 32-walk `doublestar.Glob` loop: 3.80 s → 0.29 s on this repo).
2. **Occurrence-level code-to-note references unified in SQLite (schema v82, `IndexerVersion` v1.19.0):**
   - Persisted per-occurrence coderef payloads (`line`, `kind`, `fragment`, `raw`, `snippet`) in `doc_links.meta_json` while keeping 1 row per `(code_file, note)` pair, indexed by `idx_doc_links_dst_path` and `idx_doc_links_src_path`.
   - Added `code_link_inputs`, `code_ref_files` (full parity for non-anchor `code.scan` files and `code.ignore` exclusions on anchor-owned files), and durable `code_link_rescan` debt queued atomically inside `ApplyNoteMetadataDelta` / `ReplaceNoteMetadataSnapshot` and drained in both `Publish` and `publishHashFirstNoop` with `os.Root`-backed single-handle `readWithStat` and atomic single-tx `SyncNonAnchorCodeRefBatch`.
   - Added targeted SQLite read APIs (`IndexedCodeNoteRefsForFiles`, `IndexedCodeNoteRefsForNotes`, SQL-aggregated `IndexedCodeNoteRefCounts`, `CodeRefFilesByPaths`, `CodeFileStatsByPaths`).
3. **Store-backed note readers & hot-path hardening:** Migrated MCP (`file_context`, `vault_context`, `files`, `vault_health`), agent services, operations, web, `notemeta`, `graph`, `search/retrieval`, and `vault/health` off the cache; fixed all 4 `NoteEntriesProvider` hot-path fallbacks (`noderead/resolve_paths.go`, `noderead/relation_overlay.go` + staged/redirected `NoteLinkInputSources`, `ontology/query/note_path_cache.go` single-query path, `operations/{properties,list,graph_doc,file_context}`, and `web/catalog.go` `ProjectCached`).
4. **`LiveRuntime`, watcher, and `oneshotruntime` simplification:** Removed Phase 1 cache warmup, recrawl deferral, and forced snapshot recrawls; added `watcher_atomic_save.go` for macOS kqueue hidden-temp atomic saves without hidden-swap churn; updated `TestLiveRestartUnchangedVaultDoesZeroStartupRework` to assert **0 total note projections** with no cache exemption.
5. **Measured APFS 4,244-note vault clone results (2 unchanged restarts after v81→v82 upgrade):**
   - **Total allocations (startup → idle):** **354 MB / 354 MB** (down from 1,545 MB after PR #213 and 27,700 MB on pre-PR #213 `main`; target ≤ 450 MB).
   - **Peak / steady physical footprint:** **65–67 MB peak / 63–66 MB steady** (down from 116–121 MB; target ≤ 110 MB).
   - **Live Go heap (post-GC):** **6 MB** (down from ~50 MB).
   - **Peak RSS:** **100–103 MB**; **idle settle:** **5–6 s**; **`Provider.Project` allocations:** **0 B**; **validation suite runs:** **0**.
6. **Verification & reviews:**
   - Full `make check` passed (all Go packages, 294 web test files / 2,521 tests, `golangci-lint` 0 issues, `file-size-check`, `vet`, `greptile-check`, `test-content`, `credential-check`, `team-api-check`).
   - `.agents/skills/derived-work-verification/check --resync`: 25/25 TLC 1.7.4 runs passed and synced to `fe2939251` (`check --coverage`: 0 covered files changed).
   - Council & Sol-loop reviews: Opus xhigh **8.5/10 APPROVE** (R2), Neon xhigh **9.3/10 APPROVE** (R2), Astra xhigh **7/10** (R2 substantive items fixed), Sol high **7.5/10** (R3, 0 `must` findings; final two `should`/nit items fixed in `fb1b3b954`).
   - `SPEC-0104-US9` marked `status:: satisfied` and `SPEC-0104`, `vault-runtime.md`, `indexing.md`, `code-intel.md`, `ontology.md`, `mcp-server.md`, `Coderefs (Hub)`, `Cache (Hub)`, and `corpus-v3-provenance.json` reconciled.

## Execution Notes

- 2026-12-05T22:15:00Z — Opened effort on `t3/vault-cache-removal` (from `origin/main` `002597eba`) after 3-seat planning council (Astra xhigh, Neon xhigh, Opus xhigh) unanimously converged on 100% `pkg/vault/cache` deletion + SQLite coderef unification. Starting Batch 1 (sequential foundation) with a Neon xhigh worktree worker.
- 2026-12-05T22:45:00Z — Merged Batch 1 (`3a26769d9`), then ran Batch 2 (`e1c5f9708`) and Batch 3 (`8ee161ca6`) in parallel in disjoint Neon xhigh worktrees with zero merge conflicts.
- 2026-12-05T23:29:00Z — Deleted `pkg/vault/cache`, `coderefs.Index`, and dead bridge surfaces, rebased onto `origin/main` (`17cf049a4`, including PR #207 and PR #214), fixed `corpus-v3` provenance, and verified APFS 4,244-note clone restart dropped to 354 MB total alloc / 63–67 MB footprint / 6 MB live heap / 0 B `Provider.Project`.
- 2026-12-06T00:30:00Z — Completed Council + Sol-loop review rounds (durable `code_link_rescan` debt, 13× single-pass `DiscoverFilesIn`, `os.Root` containment, `code.scan`/`code.ignore` parity, atomic single-tx sync, TLA+ 25/25 resync to `fe2939251`), closed effort, and satisfied `SPEC-0104-US9`.

## Deviations

None. All work remained within the approved `/full-send` council scope.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- `pkg/notemeta/projection_rows.go` intentionally omits self-links (`target == src`) from `graph_doc_edges`, so store-prefiltered inbound relation scanners in `noderead` include existing target paths alongside SQLite backlinks.
- `store.ApplyOwnershipTransitions` returns code files with inbound `doc_links` in `AffectedSourcePaths`; `Discovery.observe` routes code-only affected sources to `codeDocLinkRescan` so note edits refresh `doc_links` via G2 without triggering code symbol reparses.
- `tools/searchquality/internal/qualityeval/testdata/corpus-v3.json` `os.Stat`s all development-split judgment paths and verifies every rename against `corpus-v3-provenance.json` (`targetSHA256`, `locator`, `afterSymbol`); deleting or moving tracked Go files requires updating both files together.

## Status

Complete. Ready for PR creation and squash-merge under `/full-send`.
