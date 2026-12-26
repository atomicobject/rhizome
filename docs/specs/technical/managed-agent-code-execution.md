---
type: TechnicalSpec
id: SPEC-0094
aliases: [SPEC-0094]
summary: "Execute JavaScript with Rhizome operations already available and tool-owned process lifetime."
spec-status: active
last-updated: 2026-12-24
---

# Managed agent code execution

## Summary

An agent submits JavaScript, calls Rhizome operations through an available `rzm` object, and returns the evidence it needs. The execution tool owns client construction, process startup, and cleanup. This is the execution interface Drew approved after reviewing the nine-minute effort-delivery pilot in [[../../reference/analysis/persistent-code-mode-evaluation-results|the persistent code-mode evaluation]].

## Goals

- Make composed Rhizome operations directly executable without agent-managed setup.
- Preserve the existing operation contracts, evidence qualifications, and write authority.
- Finish each execution with bounded output and cleaned-up processes.

## Requirements

- Keep bounded evidence of material operation outcomes outside the script's selected return value. Preserve observed failures, partial reads and write outcomes even if later code throws. Limit this evidence to safe metadata, plus the first message of a failed `ontology_query`, cut to 240 bytes: a script that reads only the data would otherwise never learn why it is empty, and the message goes to the caller who wrote the query. A successful script alone cannot certify completion or authorize replay.
- On request, compact a uniform array of flat objects as named columns and ordered rows when doing so meaningfully reduces output. Preserve scalar values, nulls, row order and material omissions. Leave other shapes and the ordinary return contract unchanged.

- `rzm agent code execute` accepts JavaScript through `--code` or standard input. The script supports top-level `await` and `return`, with the catalog's camel-cased operation methods on `rzm`. Agents need no imports, generated files, connection manifest, interactive driver, or lifecycle calls.
- Reuse [[persistent-agent-code-mode|SPEC-0092]]'s client, catalog, shared handlers, and operation outcomes. Every supported operation is callable without a generation or selection step; `code surface` and selective `code describe` remain the discovery contract.
- One execution owns its client and server. It closes and reaps them on success, script failure, cancellation, and timeout. Independent executions do not retain JavaScript variables or require a process to survive unrelated editing or testing steps. A supplied agent session ID continues to carry the existing conversation context and deduplication semantics.
- Return one JSON envelope with execution status and the script's selected JSON value. Operation outcomes keep their existing `ok`, `exitCode`, payload, diagnostics, and evidence qualifications. Execution success does not assert that every returned operation succeeded or that the evidence is complete. Logs and errors are bounded and cannot silently corrupt the normal result envelope.
- Keep stdout below coding-agent harness truncation. Coding-agent harnesses cap command stdout near 8 KB and cut the head of longer output, which loses counts, coverage, and warnings. When the encoded envelope exceeds `--max-stdout-bytes` (default 6,144), write the script's full result to a private (0600 on Unix) file under the vault's ignored `.rhizome/state/code-execute/` directory and print a summary envelope of at most 4,096 bytes instead: `ok`, `spilled: true`, `outputFile`, `outputBytes`, `outputLines`, `mayHaveExecuted` when known, a bounded structural `summary`, `preserved` evidence qualifiers, `error`, `diagnostics`, and a fixed `hint`. The file holds the full execution envelope (`ok`, `result`, `error`, `diagnostics`, `timing`) as two-space-indented JSON, or compact JSON when nesting is deeper than 32 levels or indentation would bloat it. Spills are written under a temporary name and renamed when complete. Use a private, user-owned fallback directory (`$TMPDIR/rhizome-code-execute-<uid>` on Unix, `%LocalAppData%\rhizome\code-execute` on Windows, verified for owner and private permissions/DACL) when the vault's spill directory cannot be created, resolves outside the vault through a symbolic link, or has a path too long for the summary. The summary sheds detail until it fits; JSON is encoded without HTML escaping. `preserved` carries the top-level `warnings`, `errors`, `error`, `coverage`, `truncated`, `outputTruncated`, `omitted`, `truncatedFiles`, `unembeddedCount`, and `narrowingHint` keys, previewed when large, plus `fileOmissions`: the count of `rzm.files` entries with a `contentOmittedReason` or `contentTruncated: true` and of `rzm.files` payloads (objects with a `files` array) with `remaining > 0`, with a bounded sample. Results within the limit print inline unchanged. `--inline` or `--max-stdout-bytes 0` always prints inline; `--output-file <path>` always writes the full result there through a temporary file and rename (atomic on Unix within one directory; a best-effort replace on Windows) and prints the summary; a path too long for the summary is rejected before the script runs. If no spill location is writable, or `--output-file` cannot be written, print the full result inline with a diagnostic rather than lose it; an `--output-file` failure also exits nonzero. Pruning removes only files with the generated spill name, older than 24 hours or beyond the newest 100.
- Bound code size, output, and whole-execution duration. Syntax errors, thrown errors, non-serializable results, missing Node, excessive output, and runaway synchronous or asynchronous scripts fail explicitly. A timeout or interruption does not roll back completed mutations; retain transport uncertainty and known outcome details when available. No automatic retries.
- Rhizome calls default to read authority. Supported writes require `--read-write` plus the existing operation-specific controls and user authorization. JavaScript runs with the caller's host permissions; this execution interface is not a sandbox or a restriction on JavaScript's filesystem access.
- Installed base, Agentic Engineering, and Complex Domain guidance uses direct execution for composition. SDK generation remains available for integrations that own a JavaScript runtime. No ordinary workflow asks an agent to maintain a process across the entire task.

## Verification

Use real Node execution to verify projected multi-call results, inline and spilled output with the summary bound, omission detection, and spill pruning, shared process use within an execution, inherited session/write controls, failure reporting, bounds, cancellation, and cleanup. Exercise the compiled CLI on a disposable vault and run the installed example from fresh base/AE/Domain installations. Repeated init must preserve generated bytes. Complete repository gates and fresh independent review.

## Non-Goals

A persistent agent REPL, new daemon, automatic indexing, new operation schemas, a JavaScript security sandbox, search-ranking changes, or a new model evaluation campaign. The six consumed pilot runs remain unchanged. Main merge and release publication remain separate.
