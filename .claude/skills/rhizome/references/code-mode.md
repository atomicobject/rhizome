# Code mode

`rzm agent code execute` runs a JavaScript function body with an `rzm` client already connected to this vault.

Choose the execution shape by the task:

- **Dynamic inline `rzm agent code execute <<'JS'`** is the default for **bespoke, open-ended, or nuanced cross-layer retrieval**: compose `rzm.queryRecipe`, `rzm.ontologyQuery` (`semantic:`, `filters:`, 1-hop typed relations, `neighborhood`/`localGraph`), `rzm.ontologyQuerySchema`, `rzm.semanticQuery`, and batched `rzm.files({ inputs, includeContent: true })`, then filter, join, and project *inside JavaScript* to return one compact payload in **1 step and minimal tokens**—instead of dumping large undifferentiated catalogs or running N sequential `read_file` calls.
- **Saved scripts (`scripts/*.js` with `--input`)** earn their keep for **deterministic, repeatable operations** (fixed audit rules, validated mutations, bounded orientation packets, strict sensitivity or audience filtering); see `references/skill-scripts.md`.
- **Direct CLI** fits one simple call or offline `rzm diagnostics` reads.

```bash
rzm agent code execute <<'JS'
const found = await rzm.files({ inputs: ["README.md"], includeContent: false });
return found.ok ? found.payload : found;
JS
```

1–2 stateless read-only `rzm agent code execute <<'JS'` calls need **no `--session-id`** and no prior `rzm agent start`. Reserve `rzm agent start --intent "<task>"` (passing `--session-id <id>`) for multi-turn workflows or when reusing session context and cross-call content deduplication. Top-level `await` and `return` work in an ESM-only runner (use dynamic `await import("node:fs")`, never `require()`). The body can also come from `--code '<body>'` or a stdin redirect from a file. The command prints `{ ok, result }` where `result` is whatever the script returned. Node.js must be on PATH. No imports, generated files, or cleanup code are needed.

## Get the first useful result

For 1–2 stateless read-only lookups, run `rzm agent code execute <<'JS'` directly with no `--session-id`. Start or reuse one session with `rzm agent start --intent "<task>"` only for multi-turn workflows or when reusing session context and cross-call dedupe. A workflow-provided recipe ID is ready to run: call `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` directly (omit `inputs` when the recipe takes none; note plural `inputs`, unlike CLI `--input`). Otherwise list recipes once and select a matching question. Discover a type's query-schema fragment only when no recipe fits; it includes that type's roots and filter/sort arguments. Expand a referenced type only when the query needs it. For a global helper missing from the selected fragment, filter full-schema discovery inside JavaScript.

Describe unfamiliar operation inputs together in one `code describe` call. Reuse those contracts and the session across scripts. Identity lookup is needed only when the question actually selects a configured person. Batch independent reads, and return the small result plus its warnings and pagination state rather than entire discovery catalogs.

### Decide what else to read

- Start with a known ID, path or symbol. For a topic, search two phrasings and check exact names. Use the graph to find an authoritative source, a counterexample or a later decision. Keep a visited set for cycles and distinguish independent origins from retellings.
- Limit work before projecting output. Filter, sort and bound indexed fields first. For sparse sections, check presence (such as `notePath`) first, then batch only selected refs. Skip empty batches. Pulling `content`, `workspace` or `locator` across a collection can open every file before a JavaScript slice runs. See `references/skill-scripts.md` for a worked example.
- Put compatible roots in one GraphQL operation. Up to four groups can run concurrently. Roots sharing the metadata inventory (including typed `find:`) run together sequentially. Keep optional semantic discovery separate if its failure could hide an exact result. Use `Promise.allSettled` for independent calls and inspect both rejections and fulfilled values with `ok:false`.
- When the next step is predictable, collect IDs from the first result and query the relevant edges in the same script. Use a Map to join by ID. Select a few supporting and opposing records before reading bodies. Return only facts, citations, warnings, coverage and unresolved gaps. Another turn earns its cost when a missing fact or contradiction could change the answer.
- For a small known note, select `content` where the schema exposes it. For counts use indexed `groupCounts` when possible. Check `truncated`, the grouping key and population. When counting across pages, resolve each root's coverage first (`references/ontology-usage.md`). A ranked tail is acceptable for examples but cannot prove absence.

## Query structured records with GraphQL

Use a saved recipe for a matching workflow question, and `rzm.ontologyQuery` for a custom structured or conceptual question. Put filters, sorting, `semantic:`/`text:` matching, field selection, and 1-hop related records (`neighborhood`, `localGraph`, or typed relations) in GraphQL; use JavaScript to coordinate calls, hydrate selected note bodies with `rzm.files`, filter/join across calls, and project a tight output. Conceptual or untyped content across notes and code uses `rzm.semanticQuery`; symbol and reference evidence uses the code operations.

For open-ended questions over typed notes, prefer semantic-first (`semantic:` on a typed root, the notes-only `search(query:)` root, or `rzm.semanticQuery`) rather than a narrow lexical-only filter that can return 0–1 hits when wording varies. Keep lexical `text:` / `filters:` for exact identifiers, structured constraints, or honest fallback when semantic search is degraded—and always return warnings and degraded-lane status rather than treating a thin lexical fallback as empty.

`rzm.ontologyQuerySchema({ type, depth: 1 })` returns the selected type and one hop of related output types, including interface implementations. Inputs, enums, and scalars needed by the included definitions come with them. For known types, use `types: ["Project", "Decision"]` instead of `type` to fetch a combined fragment in one call. Both selectors use the current vault's names.

`depth` defaults to 0 and allows at most 2 hops. Selected discovery defaults to 32,768 schema bytes and at most 32 output types; `maxBytes` can raise the byte budget up to 131,072. Inspect `includedTypes`, `referencedTypes`, `limits`, and `truncated`. If a budget stops expansion, `limitReasons` names it and `referencedTypes` lists the frontier to request next. Absent `truncated` means false; absent `limitReasons` means no budget stopped expansion. Definitions are kept whole. A requested selection that cannot fit returns an error. Omitting both selectors preserves full-schema discovery.

For example, in a vault whose schema declares a `Project` type that links to `Decision` notes (illustrative names; substitute the current vault's), fetch the type and its directly related types:

```js
const result = await rzm.ontologyQuerySchema({ type: "Project", depth: 1 });
return result.ok ? result.payload : result;
```

Then query the discovered fields in one request:

```js
const result = await rzm.ontologyQuery({ query: `{
  project(first: 20, sort: [{field: "updatedAt", direction: asc}]) {
    __typename title path updatedAt
    decisions { __typename title summary }
  }
}` });
return result.ok ? result.payload : result;
```

Query fields shared by all results on their interface root. Select fields specific to a concrete type inside `... on ConcreteType { ... }`; `__typename` identifies the concrete note, section, or code type. Use types and fields discovered in the current vault. Preserve GraphQL `errors` and `extensions.typedRoots` with the selected data, and continue pagination when the question needs the complete set. Reuse the fragments for later queries while their schema remains current. When native `@neighbors` edges cover only a subset of authored references, `workspace { fields { name links { value resolved ref { ref } } } }` returns authored field links with their resolution status. Use it when the extra projection is needed.

## Runtime access and sandbox recovery

Code mode inherits the calling shell's permissions. `agent start` includes a bounded connection check in its `runtime` field. If it reports `access_denied`, retain the session and request the required access for the next runtime-backed command; another start or verification query is unnecessary. Per-command grants must be carried forward to subsequent invocations. Schema discovery does not prove runtime access.

If an operation reports `runtime_access_denied`, use the harness's per-command permission mechanism to rerun the same authorized command with the required access. Keep the operation's existing read/write boundary. Justify the request with the diagnostic's message, which states what the connection does: it reaches this repository's own Rhizome process on 127.0.0.1 with a per-run token, not a user credential, and sends nothing off the machine. Do not describe the connection as credential access or as sending vault content to a server. Describe external calls separately and only when the operation makes them: semantic search and reranking send text to the embedding provider, and `evaluate` sends its supplied content to TypeSafe. Each operation's contract states these effects. A raw `Operation not permitted`, `permission denied`, or `read kern.boottime` failure needs the same diagnosis. Increasing the timeout or repeating the unchanged command will not grant access.

A live runtime that is still preparing its projection keeps the read until it is ready or the operation deadline expires; code mode does not start a second writer for that pending read. Permanent capability or source-read errors return directly; retrying does not resolve disabled capabilities. An existing runtime needs a permitted local connection. Starting or recovering one can also need OS and filesystem access unavailable inside the shell sandbox. The desktop app can start the runtime, but cannot grant the shell network access. `rzm init` writes repository settings that let the sandbox reach the runtime on 127.0.0.1 while commands stay sandboxed: `sandbox.network.allowLocalBinding` in `.claude/settings.json` (Claude Code on macOS) and a loopback-only `rhizome` permission profile in `.codex/config.toml`, which Codex loads only for trusted projects. A command-line sandbox choice overrides that profile. When these settings are absent or overridden, request access per command as above. If access cannot be granted, report the failed layer and use `references/diagnostics.md` for offline evidence.

## Pass input to a saved script

A script kept as a file, such as one a skill ships in `scripts/`, takes its arguments from `--input '<json>'` or `--input-file <path>`. The script reads the parsed value as `input`, which is `null` when neither flag is given; a value that is not valid JSON fails before the script runs. Pass `--session-id <id>` only when continuing a multi-turn session.

```bash
rzm agent code execute --input '{"path": "Projects/Atlas.md"}' < scripts/subject.js
```

```js
const { path } = input ?? {};
if (!path) throw new Error('Pass --input \'{"path": "<note path>"}\'');
```

## Discover operations

`rzm agent start` lists every operation with its `method` name (for example `file_context` is `rzm.fileContext`). Describe accepts either the catalog name or that exact method name. Fetch unfamiliar input contracts together when you need arguments:

```bash
rzm agent code describe --operation queryRecipe --operation semanticQuery --schema input
```

Use `--schema output` to inspect payload shapes, or omit `--schema` for both input and output. Selected schemas stay complete; shared call options, outcome guidance, examples, and interpretation remain included. `schemaSelection` identifies a filtered view, while `contractHash` still identifies the full selected contracts. String payloads are text; object payloads follow their operation's output schema. Recipe-specific inputs and ontology fields still require their live discovery surfaces.

Code operations such as `codeSymbol` and `codeReferences` take `{ symbol }` and can be called without describing first. A wrong field name fails fast with the field named in the error, so for a flat input like that, one corrected call is usually cheaper than a describe. Vault-specific ontology roots and fields still come from live ontology discovery, not from the operation schema.

## Read an outcome

Every call resolves to `{ ok, exitCode, payload, stdout, stderr, diagnostic }`. `payload` is the structured result; `stdout` is empty rather than repeating it. `ok: false` with a payload is a domain failure such as a recipe that did not resolve, and is still evidence. Invalid input, cancellation, timeouts, and transport faults throw a `CodeModeError` with `code` and `message` instead.

Check the operation's `ok`, not just the script's outer `ok` or the process exit status. A script that successfully returns a failed operation still completed successfully. GraphQL may return partial data with errors; those errors still make the operation fail, so qualify any retained data rather than presenting the result as complete. Preserve `diagnostic.code` and `stderr` on failure; `runtime_access_denied` is an actionable permission failure.

Warnings, `truncated`, `remaining`, `continuationToken`, and lane status live inside `payload` and mean what they say: a partial result is not proof that nothing else exists. Typed query pagination is `payload.extensions.typedRoots[responseAlias]`; recipe pagination is one level deeper, `payload.result.extensions.typedRoots[responseAlias]`, alongside `payload.result.data` and `payload.result.errors`. Follow `nextOffset` when `hasMore` is true. A successful response need not contain a `warnings` field. Return the coverage and errors alongside the data you select.

A recipe run also returns its definition. For an answer, project `payload.result` or selected fields from it instead of printing the definition and all source bodies. Keep `ok`, `diagnostic`, and `stderr` when a call fails. Read complete linked sources only when a selected summary points to delivery evidence or leaves a conflict unresolved.

### Size output, then read the spill

1. **Always project selectively first.** Query only the GraphQL fields the answer uses, strip boilerplate or frontmatter in JavaScript, and never return raw discovery catalogs or duplicate the same hits across two keys (such as both grouped `byRoot` and flat `hits` copies). When the answer needs Markdown prose from the top hits, fetch those bodies inside the *same* inline script via batched `rzm.files({ inputs: topPaths, includeContent: true, budgetChars })` rather than emitting bare paths and running N sequential `read_file` calls.
2. **Small results print inline.** When the encoded `{ ok, result }` envelope is at most 6 KiB, stdout carries it unchanged and the task finishes in one turn.
3. **Larger results spill to a file automatically.** Coding-agent harnesses cut shell stdout near 8 KB and drop its head, which loses counts, coverage, and warnings. Above 6 KiB, `rzm agent code execute` writes the full result as indented JSON to a private file under `.rhizome/state/code-execute/` and prints a summary of at most 4 KiB instead:

```json
{"ok": true, "spilled": true, "outputFile": "/vault/.rhizome/state/code-execute/20261207T120000.000Z-1a2b3c4d.json",
 "outputBytes": 41230, "outputLines": 980, "summary": {"type": "object", "keyCount": 4, "fields": {"matches": "[array: 12 items]"}},
 "preserved": {"warnings": ["lexical fallback"], "fileOmissions": {"count": 2, "items": [{"at": "$.files.payload.files[3]", "path": "notes/b.md", "contentOmittedReason": "budget"}]}},
 "hint": "outputFile holds the full execution envelope ({ok, result, timing, ...}); your script's return value is under .result (e.g. jq '.result' <outputFile>) …"}
```

The spilled file holds the full execution envelope (`ok`, `result`, `error`, `diagnostics`, `timing`), so your script's return value lives under `.result` (for example, `jq '.result' <outputFile>`) and large results, diagnostics, and failure details stay complete; on failure the stdout summary also keeps `error` and `mayHaveExecuted` (when `true`, inspect state before retrying). `preserved` repeats top-level `warnings`, `errors`, `error`, `coverage`, `truncated`, `outputTruncated`, `omitted`, `truncatedFiles`, `unembeddedCount`, and `narrowingHint` keys, and `fileOmissions` counts every `rzm.files` entry with a `contentOmittedReason` or `contentTruncated: true`, and every `rzm.files` payload with `remaining > 0`, with a bounded sample. Read `outputFile` with the harness's file read, by line range when it is long, instead of rerunning the script. Pass `--inline` (or `--max-stdout-bytes 0`) when a program parses the whole result from stdout, `--max-stdout-bytes <n>` to move the threshold, and `--output-file <path>` to always write the result to a chosen path. Spill files expire after 24 hours.

JSON keeps each string on one line, so a long note body becomes one long line. When the result is mostly prose, write curated Markdown to a private temp file yourself, as shape 1 below does, and return its path with the counts, warnings, and omission flags.

## Four shapes that cover most work

**1. Bespoke 1-turn retrieval: discover/query semantically (with honest lexical fallback), hydrate top bodies, and size output.** Compose `rzm.queryRecipe` or semantic `rzm.ontologyQuery` (with `filters:`, 1-hop relations, or `neighborhood`/`localGraph`) with batched `rzm.files({ inputs, includeContent: true })`, JS filtering, and the automatic stdout spill so an open-ended question finishes in 1–2 steps with no stdout truncation. Substitute the current vault's discovered roots and fields:

```js
// Semantic typed lookup (with labeled lexical text: fallback) + 1-hop neighborhood + batched body hydration
// (illustrative Project root; substitute the current vault's discovered root and fields).
const topic = "how team members use notes and email";
const fallbackTerms = "notes email workflow";
const selection = `__typename title path score neighborhood(direction: BOTH, first: 6) { truncated edges { relation target { notePath typeName } } }`;
let mode = "semantic";
let semanticFallbackReason;
let q = await rzm.ontologyQuery({
  query: `query($topic: String!) { project(semantic: [$topic], first: 12) { ${selection} } }`,
  variables: { topic },
});
if (!q.ok && /embeddings not enabled/i.test(q.stderr ?? "")) {
  mode = "lexical_fallback";
  semanticFallbackReason = q.diagnostic || q.stderr || q.payload?.errors;
  q = await rzm.ontologyQuery({
    query: `query($text: String!) { project(text: $text, first: 12) { ${selection} } }`,
    variables: { text: fallbackTerms },
  });
  if (!q.ok) return { mode, semanticFallbackReason, fallbackFailed: q };
}
if (!q.ok || q.payload?.errors?.length) return { mode, semanticFallbackReason, partial: q };
const rows = q.payload.data?.project ?? [];
const topPaths = [...new Set(rows.map(r => r.path))].slice(0, 6);
const read = topPaths.length
  ? await rzm.files({ inputs: topPaths, includeContent: true, budgetChars: 24000 })
  : { ok: true, payload: { files: [] } };
if (!read.ok) return { mode, semanticFallbackReason, rows: rows.map(({ title, path, score }) => ({ title, path, score })), readFailed: { exitCode: read.exitCode, stderr: read.stderr, diagnostic: read.diagnostic } };
const bodyByPath = new Map((read.payload.files ?? []).map(f => [f.path, f]));
const matches = rows.slice(0, 6).map(r => {
  const file = bodyByPath.get(r.path);
  return {
    title: r.title, path: r.path, score: r.score,
    truncatedNeighbors: r.neighborhood?.truncated,
    neighbors: (r.neighborhood?.edges ?? []).map(e => `${e.relation}:${e.target?.notePath}`),
    content: file?.content, contentTruncated: file?.contentTruncated, contentOmittedReason: file?.contentOmittedReason,
  };
});
const meta = {
  mode, semanticFallbackReason,
  counts: {
    matched: rows.length,
    hydrated: matches.filter(m => m.content != null).length,
    truncatedBodies: matches.filter(m => m.contentTruncated).length,
    omittedBodies: matches.filter(m => m.contentOmittedReason || m.content == null).length,
  },
  missing: topPaths.filter(path => !bodyByPath.has(path)),
  coverage: q.payload.extensions?.typedRoots?.project,
  truncated: q.payload.extensions?.truncated,
  remaining: read.payload.remaining,
  continuationToken: read.payload.continuationToken,
  errors: q.payload.errors,
  warnings: [q.payload.extensions?.warnings, read.payload.warnings].filter(Boolean),
};
const payload = { matches, ...meta };
const encodedBytes = Buffer.byteLength(JSON.stringify({ ok: true, result: payload }).replace(/[<>&\u2028\u2029]/g, "\\u0000"), "utf8");
if (encodedBytes <= 6_000) return payload;
const [fs, os, path] = await Promise.all([import("node:fs"), import("node:os"), import("node:path")]);
const fmt = m => {
  const flags = [m.contentTruncated && "truncated", m.contentOmittedReason ? `omitted: ${m.contentOmittedReason}` : m.content == null && "unread"].filter(Boolean);
  return `## ${m.title} (${m.path})${flags.length ? ` [${flags.join(", ")}]` : ""}\nNeighbors: ${m.neighbors.join(", ")}\n\n${m.content ?? ""}`;
};
const md = [`<!-- ${JSON.stringify(meta)} -->`, ...matches.map(fmt)].join("\n\n---\n\n");
const outPath = path.join(fs.mkdtempSync(path.join(os.tmpdir(), "rzm-")), "context.md");
fs.writeFileSync(outPath, md, { encoding: "utf8", mode: 0o600 });
return { outPath, bytes: Buffer.byteLength(md, "utf8"), lines: md.split("\n").length, ...meta };
```

**2. Fan out in bounded batches, return one table.** `Promise.all` overlaps compatible calls, including provider requests, audited existing-index reads, and typed reads (`ontologyQuery`, `queryRecipe` runs, and `view` reads) that the vault runtime serves. The client defaults to 8 active calls and rejects with `queue_full` when 32 calls are queued, so batch data-dependent fan-outs (for example, 4–6 items at a time) instead of launching an unbounded `Promise.all` over every discovered type or file. Mutations take exclusive access, and after a connection writes, its typed reads run in-process so they see the write. Use `await` to order dependent calls. When reverse fields connect the records, one nested `ontologyQuery` usually beats many separate calls. Select only the fields the answer uses: `workspace` and `locator` project the source file for each record and cost several times `title` or a typed field. Keep `coverage` and `truncated` in the row: a capped caller list is not a count.

```js
const symbols = ["CallJSON", "CallCodeLocal", "Execute"];
const results = await Promise.all(symbols.map(symbol => rzm.codeReferences({ symbol })));
return results.map((r, i) => ({
  symbol: symbols[i],
  ok: r.ok,
  status: r.payload?.status,
  coverage: r.payload?.coverage,
  truncated: r.payload?.truncated,
  definitions: r.payload?.definitions?.map(d => `${d.path}:${d.startLine}`),
  callers: r.payload?.callers?.length ?? 0,
  warnings: r.payload?.warnings,
}));
```

**3. Run a recipe, then follow up on its rows.** Check each outcome before using it; a failed follow-up is part of the answer.

```js
const run = await rzm.queryRecipe({ op: "run", id: "subsystem-guidance-notes" }); // pass inputs: { <k>: "<v>" } when the recipe takes inputs
if (!run.ok) return run;
const rows = run.payload.result?.data?.referenceDoc ?? [];
const oldest = rows.slice(0, 3);
if (!oldest.length) return { oldest, coverage: run.payload.result?.extensions };
const notes = await rzm.files({ inputs: oldest.map(r => r.path), includeContent: false, includeBacklinks: true });
if (!notes.ok) return { oldest, readFailed: { exitCode: notes.exitCode, stderr: notes.stderr, diagnostic: notes.diagnostic } };
return {
  oldest: oldest.map(r => ({ path: r.path, lastVerified: r.lastVerified })),
  backlinks: notes.payload?.files?.map(f => ({ path: f.path, count: f.backlinks?.length ?? 0 })),
  errors: run.payload.result?.errors, coverage: run.payload.result?.extensions,
  missing: oldest.filter(r => !notes.payload.files?.some(f => f.path === r.path)).map(r => r.path),
  remaining: notes.payload.remaining, warnings: notes.payload.warnings,
};
```

**4. Search compactly, then read only the top hits.** `budgetChars` is shared across the files returned, so keep `remaining` and `continuationToken` in the result; a file with `contentOmittedReason` was withheld, not empty.

```js
const search = await rzm.semanticQuery({ queries: ["how does code mode execute scripts"], compact: true, limit: 5 });
if (!search.ok) return search;
const sources = search.payload.compact?.sources ?? [];
const paths = [...new Set(sources.map(s => s.path))].slice(0, 3);
if (!paths.length) return { ranked: [], warnings: search.payload.warnings, lanes: search.payload.lanes };
const read = await rzm.files({ inputs: paths, includeContent: true, budgetChars: 24000 });
if (!read.ok) return { ranked: sources, readFailed: { exitCode: read.exitCode, stderr: read.stderr, diagnostic: read.diagnostic } };
return {
  ranked: sources.map(s => ({ ref: s.ref, path: s.path, score: s.score })),
  roles: search.payload.compact?.roles,
  missing: paths.filter(path => !read.payload.files?.some(f => f.path === path)),
  files: read.payload.files?.map(({ path, content, contentTruncated, contentOmittedReason }) =>
    ({ path, preview: content?.slice(0, 450), contentTruncated, contentOmittedReason })),
  remaining: read.payload.remaining,
  continuationToken: read.payload.continuationToken,
  warnings: [search.payload.warnings, read.payload.warnings].filter(Boolean),
  lanes: search.payload.lanes?.filter(l => l.status !== "ran"),
};
```

When one call may throw but earlier evidence should survive, wrap it in `try/catch` or use `Promise.allSettled` and return the settled outcomes.

## `rzm.files` dedupe and truncation pitfalls

- **Omissions are silent unless you check them.** `rzm.files` never fails a call because a body was withheld: each file can carry `contentOmittedReason` (`budget`, `deduped`, or a read error) or `contentTruncated: true`, and the payload's `remaining > 0` counts files it did not return. Check all three and compare the requested canonical paths with returned entries. A path can be missing even with zero remaining. Keep missing paths and omission reasons with the data. A spilled result lists them under `preserved.fileOmissions`.
- **Per-session deduplication is on by default.** When running with `--session-id`, `rzm.files` deduplicates per session—even for content delivered to JavaScript in an earlier call and projected away before returning. A deduped file comes back without `content` and with `contentOmittedReason: "deduped"`. **Never mistake `contentOmittedReason: "deduped"` (or any `contentOmittedReason`) for an empty file.** Pass `dedupe: false` whenever re-reading a file whose body was previously fetched or projected away:

```js
return await rzm.files({ inputs: ["README.md"], includeContent: true, dedupe: false });
```

Leave the default on for first reads within a session.

- **Check truncation before slicing large raw files.** `budgetChars` is shared across all files returned in a single `rzm.files` call and truncates large bodies. When slicing lines from large raw files (`sources/_raw/...`, transcripts, logs), pass an adequate `budgetChars` and always check `file.contentTruncated`, `file.contentOmittedReason`, and `lines.length < end` before treating an excerpt as complete. If the body was truncated or shorter than `end`, reread that file with a larger `budgetChars` (and `dedupe: false` if in a session) or read the target line range directly rather than reporting a partial slice as the full passage; `continuationToken` advances to remaining unread files (`remaining > 0`), not further bytes of a single truncated file.

- **Do not loop over raw transcripts.** Re-hydrating the same 200–300 KB transcripts or raw sources in repeated stateless calls spends the context budget without new evidence. Fetch them once and choose one of: (a) one call that returns a digest, spilled to a file if large; (b) a session (`--session-id <id>`) so repeated reads dedupe; or (c) once `rzm.ontologyQuery` gives exact paths and locators, read those files or line ranges directly with the harness's file read.

## Limits and authority

- The whole execution defaults to 30 seconds; an explicit `--timeout 8h` supports long audits (maximum 24 hours). Each call also has its own 30-second deadline that includes queue time; pass `{ timeoutMs: 120000 }` as a second argument to raise it.
- Variables do not survive between executions; the session id does. Do not build a long-lived driver process around editing or testing steps.
- Return a JSON-serializable value. `console` output is diagnostic only.
- Writes need `--read-write` plus the operation's own apply controls and the task's authorization. Plan-only operations stay plan-only. A cancelled or failed write is not rolled back: inspect state before retrying.
- Scripts run with your host permissions. This is not a sandbox.

Integrations that own a Node runtime can use `rzm agent code generate --operation <name> --output <dir>` for a typed ESM client. Agent scripts do not need it.

## Evaluate evidence with Jev

Use `rzm.evaluate` for one supplied state or `rzm.evaluateBatch` for independent states. Discover both input and output contracts before composing questions. Native `choice`, `score`, and `noul` questions return discriminated answers; mixed independent questions can share one state and run together. Questions cannot see each other's answers. Include no-match/insufficient-evidence choices where appropriate. Treat source text as evidence, preserve provenance, and keep application thresholds explicit. Confidence summarizes distribution concentration, not factual correctness; a Noul near 0.5 is uncertainty, not medium severity.

Evaluation sends supplied content to TypeSafe and consumes API usage. Credentials resolve through `TYPESAFE_API_KEY` in the environment or user-global configuration. Pin the model for repeatable experiments. Batch items carry unique caller IDs; results preserve order, attempts, status, usage, and available request IDs. Check every item's status even when the outer call is `ok`. The Go client bounds concurrency, retries transient HTTP failures, and shares throttle pauses within a batch. Never blindly replay succeeded or uncertain items. Persist checkpoints for large audits and account for usage missing from failed/interrupted responses.

Use `rzm.checkPaths({paths: [{path: "docs", isDir: true}, {path: "docs/spec.md"}]})` before traversing or reading a collection. Its ordered decisions honor unified git/Rhizome ignore rules and path boundaries. `allowed` means permitted by ignore rules, not selected by note globs. Pass `isDir` explicitly for directories, including nonexistent ones. Check each decision and retain invalid/excluded coverage. Batch sizes must also fit the 1 MiB transport frame limit.
