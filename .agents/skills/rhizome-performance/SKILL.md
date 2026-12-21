---
name: rhizome-performance
description: Investigate slow Rhizome indexing, queries, views or refreshes in the Rhizome source repository. Use for bottleneck searches and performance claims. For vault troubleshooting alone, use the rhizome skill.
---

# Investigate Rhizome performance

Pick a reproducible action and define when the result is useful. For example, measure until the correct title and first citation appear, or until a query reflects an edit. Check retained evidence with the `rhizome` skill's [diagnostics guide](../rhizome/references/diagnostics.md) before repeating expensive work. Use disposable vaults.

## Trace the cost

Start at the caller. Follow the request through the [owning subsystems](../../../docs/reference/subsystems/README.md) to SQLite or disk and back to the screen. Count the work at each boundary. One batched request can rebuild an alias inventory per item. Check existing capabilities against the running build before accepting a workaround.

| Workload | Vary separately | Inspect |
| --- | --- | --- |
| One edit | Unrelated notes, incoming links, schema changes | Discovery, pending paths, verification scans, publication and the first fresh query |
| One lookup or page | Population, match count, aliases, relationship density | Query plan, rows visited, fields loaded, repeated resolutions and file opens |
| Open or refresh a view | Visible rows, hidden tabs, cold entry and return | Duplicate requests, data-ready signal, correct rendered content and invalidation |

Hold the requested answer fixed as the background population grows. Then vary the answer size. Predict which count should change. Isolate one cause at a time and keep an ordinary small workload as a control.

## Verify the finding

- Compare identical fixtures, timestamps, index state, build settings and cache warmth. Alternate builds, repeat samples and disclose contention. Separate server, rendering and end-to-end times.
- Compare ordered results, canonical refs, warnings, truncation and errors. Exercise stale or missing state. Check edits against a fresh rebuild and retained views after reconnect. Discard a shortcut that loses evidence or changes notifications.
- For a fix, pair output parity with a work bound. See the [page tests](../../../pkg/app/views/execute_indexed_test.go) and [checkpoint tests](../../../pkg/ontology/checkpoint_readiness_test.go). Follow the repository's normal gates.
- Report the caller, cause, affected workload, reproduction command, sample count, absolute times, work counts and tradeoffs. Separate prototype results from verified changes. Leave user-visible improvement unknown when only a handler was timed.
