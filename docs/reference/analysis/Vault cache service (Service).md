---
type: ReferenceDoc
summary: "Authority note for `cache.Service`: lifecycle, stored shape, refresh semantics, and safe-change boundaries."
reference-kind: analysis
derived-from:
  - docs/reference-notes/Vault cache service (Service).md
last-verified: 2026-04-12
status: active
---

# Vault cache service (Service)

> [!NOTE]
> **Retired (historical analysis only):** `pkg/vault/cache` was deleted in [[docs/efforts/2026-12-05-17-15-vault-cache-removal|EFF-2026-12-05-17-15]]. Reads now use disk + SQLite directly, and watcher reconciliation lives directly in `pkg/app/bootstrap`.

## Summary

`cache.Service` maintains the in-memory note view: content, derived metadata, dirtiness, ignore rules, and refresh-driven reconciliation with disk.

## Contracts

- `EnsureReady` performs the initial crawl before steady-state refresh use
- watch events become coalesced dirty markers, not immediate full reindexes
- stale mode triggers full resync on next refresh
- `EntriesSnapshot` is the safe refresh-aware read boundary
- derived-cache invalidation flows through the service version counter

## Related

- [[Dirty tracking + Refresh semantics]]
- [[Watcher design + degraded mode]]
- [[Ignore + exclude rules]]
