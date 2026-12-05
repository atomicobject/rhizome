---
summary: "Runbook for diagnosing stale cache data, WatchHub failures, ignore drift, and bursty filesystem events; includes quick repro and what to inspect."
tags: [type/runbook, subsystem/cache]
---

# Debugging cache staleness + watcher issues

> [!NOTE]
> **`pkg/vault/cache` was removed in [[docs/efforts/2026-12-05-17-15-vault-cache-removal|EFF-2026-12-05-17-15]].** Note reads now go directly to disk and SQLite; watcher event handling lives in `pkg/app/bootstrap/{watcher_pending,watcher_atomic_save,live_ownership}.go` and `pkg/vault/watchhub/`.

### What this runbook is for

Use this when indexed views or search feel stale, watch events appear to be missed, or resyncs are happening too often.

### Common symptoms → likely causes

- **Index missing recent edits**
  - likely: watch events not reaching `unifiedSemanticWatcher`; check WatchHub subscriptions, `watcher_pending.go`, and `watcher_atomic_save.go`
- **Frequent full resyncs**
  - likely: WatchHub stale signals (overflow, ignore changes, directory renames) or `batch_failed` recovery

### What to inspect in code

- WatchHub & watcher wiring:
  - `pkg/app/bootstrap/live_search.go` setup of `watchhub.NewHub`, roots, and subscriptions
  - `pkg/app/bootstrap/watcher_pending.go` and `pkg/app/bootstrap/watcher_atomic_save.go` event → dirty mapping
- Structural reconciliation & live indexing:
  - `pkg/app/bootstrap/live_ownership.go` batch admission, resync, and recovery

### Quick repro checklist

- Create/modify/delete a markdown file and verify watcher batch completion (`SyncWatcher` / `live-epochs.jsonl`).
- Rename a directory to ensure a stale+resync path is triggered.
- Touch `.rhizome/ignore` to force ignore reload + stale.

### Tests

- `go test -race -tags fts5 ./pkg/vault/watchhub/... ./pkg/app/bootstrap/...`

### WatchHub → stale triggers

- watcher errors / channel closure
- overflow in pending add queue
- ignore-file events
- directory rename
- leader/follower resync hints

### Related

- [[Watcher design + degraded mode]]
- [[Dirty tracking + Refresh semantics]]
- [[Ignore + exclude rules]]
