# Code mode

`rzm agent code execute` runs a JavaScript function body with an `rzm` client already connected to this vault.

## Plan the first read

Use the direct CLI for one lookup. For a multi-step question, write one inline `rzm agent code execute <<'JS'` program that returns the evidence needed to answer. Ask what you would do with each likely result. Put predictable follow-ups in the program. Leave a new model round for a material ambiguity, changed scope or missing evidence that requires judgment.

- **Known note and updates.** In one execution, discover links, select distinct paths, then read the original and decisive updates together. See the [worked example](skill-authoring.md#follow-references-in-one-model-round-trip). For small known paths, skip discovery and call `rzm.files` directly.
- **Structured question.** Put compatible roots and cheap relations in one GraphQL query. Feed returned IDs into one detail batch. Include the observations that could overturn the apparent answer, even if the question sounds like a simple status check.
- **Independent sources.** Ask the host for independent authorized reads in the same turn. Keep connector access with the host. Within code mode, use `Promise.allSettled` for independent bounded calls when one failure should leave the other usable. Inspect both rejections and fulfilled `ok: false` results. A file batch beats a promise per file.
- **Fixed contract.** Reuse a suitable recipe, audit, audience filter or validated writer. See `references/skill-scripts.md`. Keep question-specific selection inline.

Top-level `await` and `return` work in the ESM runner. Use dynamic `await import("node:fs")`, never `require()`. The body can also come from `--code '<body>'` or stdin. The CLI prints `{ ok, result }` for a small success. When returning many flat rows with identical keys, use `rzm agent code execute --table`. If it saves space, the CLI prints `{format:"table", columns, rows}` under `result`. Read cells in column order. This leaves the JavaScript values unchanged. Keep warnings and coverage even when that means returning a richer object. Check `diagnostics` for `outcome_evidence` even after a successful script. It summarizes observed failures, partial pages, omissions and writes. A later page can close an earlier gap. Verify uncertain writes before retrying. Node.js must be on PATH. No client generation is required.

## Get the first useful result

For 1–2 stateless read-only lookups, run `rzm agent code execute <<'JS'` directly with no `--session-id`. Start or reuse one session with `rzm agent start --intent "<task>"` only for multi-turn workflows or when reusing session context and cross-call dedupe. A workflow-provided recipe ID is ready to run: call `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` directly (omit `inputs` when the recipe takes none; note plural `inputs`, unlike CLI `--input`). Skip discovery for a known query. Otherwise use a matching recipe or inspect just the relevant part of the graph below.

Use the inputs and result paths already supplied by the domain skill. For a known recipe, check `q.ok` and `q.payload.result.errors` before selecting from `q.payload.result.data`. For `rzm.ontologyQuery({ query, variables })` the data and errors are directly under `payload`. If a contract is missing, describe unfamiliar inputs together in one `code describe` call. Look up identity only when the question selects a configured person. Batch refs or files and return selected evidence with warnings and pagination state.

### Decide what else to read

Reuse results for the same scope, revision and time window. A citation needs a stable path or ref and a deciding passage. Preserve line numbers when required so you can cite the passage without a second read. On a known loopback denial, request the required permission for just the blocked command (see [runtime access](#runtime-access-and-sandbox-recovery)). Preserve successful reads.

Keep a small selected record whole when sampling would cost another turn. For a long record, inspect the fetched text before clipping. Number lines before filtering with `content.split(/\r?\n/).map((text, i) => ({ line: i + 1, text }))`. Keep the original terms alongside the current state. Taking only the first or last lines can lose either one. Select dated passages about the specific item, its unresolved prerequisites, contrary evidence and direct delivery. Keep surrounding attribution, links and locators. Include the later update separately. Progress on another item cannot close this one. Stop when the evidence supports the answer, even if unrelated material remains unread.

- Start with a known ID, path or symbol. For a topic, search two phrasings and check exact names. Use the graph to find an authoritative source, a counterexample or a later decision. Keep a visited set for cycles and distinguish independent origins from retellings.
- Limit work before projecting output. Filter, sort and bound indexed fields first. For sparse sections, check presence (such as `notePath`) first, then batch only selected refs. Skip empty batches. Pulling `content`, `workspace` or `locator` across a collection can open every file before a JavaScript slice runs. See `references/skill-scripts.md` for a worked example.
- Put compatible roots in one GraphQL operation. Up to four groups can run concurrently. Roots sharing the metadata inventory (including typed `find:`) run together sequentially. Keep optional semantic discovery separate if its failure could hide an exact result. Use `Promise.allSettled` for independent calls and inspect both rejections and fulfilled values with `ok:false`.
- When the next step is predictable, collect IDs from the first result and query the relevant edges in the same script. Join by canonical ref, or by path for whole files. Keep distinct records in the same file separate. Reserve room for later corrections and conflicting evidence before sampling. Return dated claims with status, attribution, citations, warnings and gaps. Flag excerpts you clip yourself, even when the source read was complete. Another turn earns its cost when a missing fact or contradiction could change the answer.
- For a small known note, select `content` where the schema exposes it. For counts use indexed `groupCounts` when possible. Check `truncated`, the grouping key and population. When counting across pages, resolve each root's coverage first (`references/ontology-usage.md`). A ranked tail is acceptable for examples but cannot prove absence.

## Query structured records with GraphQL

**Explore an unfamiliar graph.** Use `rzm agent ontology-query-schema --map --about "release"` or `await rzm.ontologyQuerySchema({map:true, about:"release"})`. Drop the term for an overview or use `type` for an exact match. Use `payload.map.types[].example` from a preview or selected type. Adapt it to the local fields. Schema links describe possibilities. For a filterable key, run `lookup` with `variables: {key: "…"}` and require one match. Use its canonical ref, or nest the neighborhood on the root in that query. A neighborhood covers indexed edges only. The map groups links by which type declares the field. For a neighborhood use the row’s `direction` when present, even if it differs from the group. Read `typedOnly` links through the declared fields.

Given a canonical `ref`, ask about both directions only when a new link could change your answer. Count edges on this page, including repeats. If truncated, narrow by direction, relation or type before claiming absence. A sample identifies one neighbor. Inspect the edge provenance before treating a nonstructural backlink as authored. Use typed fields to follow a known link directly.

```graphql
query Explore($ref: String!) {
  node(ref: $ref) {
    neighborhood(direction: BOTH, first: 200) {
      truncated
      groups { direction relation targetType structural count sample { ref } }
    }
  }
}
```

**Explain an expensive read.** Pass a live type name as `type`, then match the intended filters and selected fields. This reports the planner's choices. Residual filters may require examining candidates after the indexed lookup. Use sibling roots to ask independent questions, nest dependent edges and batch selected details. Skip the plan for a familiar lookup.

```graphql
query Explain($type: String!) {
  ontology {
    queryPlan(type: $type, select: ["title"]) {
      execution projection pushedFilters residualFilters warnings { code }
    }
  }
}
```

| Question | Start with |
| --- | --- |
| Which record is this? | Pass a supported canonical locator to `node(ref:)`. Verify the returned identity. For a business ID, filter its field on the typed root. |
| Which of these records resolve? | Deduplicate canonical refs, skip an empty batch and use `nodes(refs:)`. Check per-item errors and page truncation. |
| How many match? | Use a relationship count or indexed `groupCounts` with the intended filters and distinctness. |
| What belongs on this page? | Filter and sort at the root. Select cheap fields, then batch expensive details only for the rows that need them. |
| Did we check every match? | Follow each alias in `extensions.typedRoots` through its next offsets. Narrow or partition at an unknown candidate bound. Report any uncovered scope. |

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

## Revisit a team's working conclusion

Start with the decision and the records it relies on. Identify what would change the recommendation. The original author could not have named a relationship introduced later. For a team read with permission to see the whole selection, this inline example takes canonical refs in `input.refs`. It follows authored structural edges once, then checks the far ends for other incoming evidence. Adapt the direction and fields to the question. Use the approved scoped reader throughout for restricted audiences.

```js
const seeds = [...new Set(input.refs)]
if (!seeds.length || seeds.length > 20) throw Error('Choose 1–20 starting records')
async function read(refs, selection) {
  const q = await rzm.ontologyQuery({
    query: 'query($refs:[String!]!){nodes(refs:$refs,first:40){items{requestedRef error{code} node{__typename ' + selection + '}}}}',
    variables: {refs},
  })
  if (!q.ok || q.payload.errors?.length) throw Error('Inspect the failed graph read')
  return {items:q.payload.data.nodes.items, warnings:q.payload.extensions?.warnings}
}
const start = await read(seeds, 'neighborhood(direction:BOTH,first:20){truncated edges{structural direction relation target{ref}}}')
const known = new Set(seeds)
const linked = new Set()
for (const row of start.items) {
  for (const e of row.node?.neighborhood.edges ?? []) {
    if (e.structural && !known.has(e.target.ref)) linked.add(e.target.ref)
  }
}
const refs = [...linked].slice(0, 40)
const incoming = refs.length ? await read(refs, 'neighborhood(direction:INBOUND,first:40){truncated groups{structural relation targetType count sample{ref}}}') : undefined
return {start, incoming, skipped:linked.size - refs.length}
```

Keep the branch names and gaps. A sample is a lead. Resolve the new evidence, including who said it and when, before revising the conclusion. Use `edge` if the indexed relation has a different name from its field. For `typedOnly` inspect the source type's forward field or filter. An empty reverse field can miss the link.

If an update is authorized, use the [authoring sequence](structured-markdown.md). Preserve the original decision, record what changed and why, link the evidence and affected work, and distinguish a proposal from an agreement. Keep private advice out of shared records. A future reader should be able to rerun the decisive selection with a different assumption. Save a parameterized query or small calculation when it earns reuse. Re-read the changed record and check the link from the other end. A stale reference, unresolved ID or cut page is a reason to qualify the conclusion.

## Runtime access and sandbox recovery

Code mode inherits the calling shell's permissions. A child agent or another provider can run under a different sandbox. When delegating after a denial, tell the worker which operation failed and which local access it needs. Select an authorized host mode that grants that access. A parent grant may cover only one command. Keep the worker's task and write scope unchanged.

If an existing `agent start` reports `runtime.state` of `access_denied`, retain the session and request access for the next runtime-backed command. Skip repeated starts and probes. A schema read can succeed without runtime access. A script can also return success after projecting away a failed operation. Check the returned `diagnostics` and each outcome. Managed execution records the first runtime denial there even when the script returns only selected fields. Retry only blocked reads after access changes. For a possible partial write, check the target before deciding whether to retry. A repository trust refusal is separate. Do not grant trust to repair runtime access.

For `runtime_access_denied`, use the host's per-command permission mechanism for the affected operation. Keep the operation's existing read/write boundary. Justify the request with the diagnostic's message, which states what the connection does: it reaches this repository's own Rhizome process on 127.0.0.1 with a per-run token, not a user credential, and sends nothing off the machine. Do not describe the connection as credential access or as sending vault content to a server. Describe external calls separately and only when the operation makes them: semantic search and reranking send text to the embedding provider, and `evaluate` sends its supplied content to TypeSafe. Each operation's contract states these effects. A raw `Operation not permitted`, `permission denied`, or `read kern.boottime` failure needs the same diagnosis. Increasing the timeout or repeating the unchanged command will not grant access.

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

Use `rzm agent code surface --about "file"` to find methods by name, summary or effects. Drop the filter for the whole inventory. Check effects before invoking a method. Describe accepts either the catalog name or that exact method name. Fetch unfamiliar input contracts together when you need arguments:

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

The inline threshold is a transport limit. A longer result with the deciding passages can save several research turns. Use [the skill measurement workflow](skill-evaluation.md) to check whether the extra bytes save a model round.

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

JSON keeps each string on one line, so a long note body becomes one long line. When the result is mostly prose, prefer short excerpts with locators and clipping flags. Reserve a private Markdown file for a requested long-form result.

## Four shapes that cover most work

**1. Bespoke 1-turn retrieval: discover/query semantically (with honest lexical fallback), hydrate top bodies, and size output.** Compose `rzm.queryRecipe` or semantic `rzm.ontologyQuery` (with `filters:`, 1-hop relations, or `neighborhood`/`localGraph`) with batched `rzm.files({ inputs, includeContent: true })`, JS filtering, and the automatic stdout spill so an open-ended question finishes in 1–2 steps with no stdout truncation. Adapt the paragraph terms, roots and fields to the question and live schema.

```js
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
  const paragraphs = file?.content?.trimEnd().split(/\r?\n\s*\r?\n/);
  const excerpts = paragraphs?.filter((p, i) => /email|notes|pending|blocked|revers|delivered/i.test(p) || i === paragraphs.length - 1);
  return {
    title: r.title, path: r.path, score: r.score,
    truncatedNeighbors: r.neighborhood?.truncated,
    neighbors: (r.neighborhood?.edges ?? []).map(e => `${e.relation}:${e.target?.notePath}`),
    excerpts, clipped: excerpts?.length < paragraphs?.length,
    contentTruncated: file?.contentTruncated, contentOmittedReason: file?.contentOmittedReason,
  };
});
const meta = {
  mode, semanticFallbackReason,
  counts: {
    matched: rows.length,
    hydrated: matches.filter(m => m.excerpts != null).length,
    truncatedBodies: matches.filter(m => m.contentTruncated).length,
    omittedBodies: matches.filter(m => m.contentOmittedReason || m.excerpts == null).length,
  },
  missing: topPaths.filter(path => !bodyByPath.has(path)),
  coverage: q.payload.extensions?.typedRoots?.project,
  truncated: q.payload.extensions?.truncated,
  remaining: read.payload.remaining,
  continuationToken: read.payload.continuationToken,
  errors: q.payload.errors,
  warnings: [q.payload.extensions?.warnings, read.payload.warnings].filter(Boolean),
};
return { matches, ...meta };
```

**2. Fan out in bounded batches, return one table.** `Promise.all` overlaps compatible calls, including provider requests, audited existing-index reads, and typed reads (`ontologyQuery`, `queryRecipe` runs, and `view` reads) that the vault runtime serves. The client defaults to 8 active calls and rejects with `queue_full` when 32 calls are queued, so batch data-dependent fan-outs (for example, 4–6 items at a time) instead of launching an unbounded `Promise.all` over every discovered type or file. Mutations take exclusive access, and after a connection writes, its typed reads run in-process so they see the write. Use `await` to order dependent calls. When reverse fields connect the records, one nested `ontologyQuery` usually beats many separate calls. Select only the fields the answer uses: `workspace` and `locator` project the source file for each record and cost several times `title` or a typed field. Keep `coverage` and `truncated` in the row: a capped caller list is not a count.

```js
const symbols = ["CallJSON", "CallCodeLocal", "Execute"];
const results = await Promise.all(symbols.map(symbol => rzm.codeReferences({ symbol })
  .catch(error => ({ ok: false, stderr: String(error) }))));
return results.map((r, i) => ({
  symbol: symbols[i],
  ok: r.ok, failure: r.ok ? undefined : [r.diagnostic, r.stderr],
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
const run = await rzm.queryRecipe({ op: "run", id: "subsystem-guidance-notes" });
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
    ({ path, preview: content?.slice(0, 450), clipped: content?.length > 450, contentTruncated, contentOmittedReason })),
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

## Ask for independent interpretations

When the host permits model calls, `rzm.generate` can give separate readers different authorized evidence without sharing the first theory. This sends the supplied prompt to a configured provider and incurs usage. Check the provider, scope and data policy first. See `rzm agent code describe --operation generate --schema input`. Allow time for both the script and each call.

For example, have each reader reconstruct what one participant was told by a particular date. Select only that participant's passages. Ask the same neutral question and require refs, line numbers and exact quotes in the output schema. Use `Promise.allSettled` on a small number of independent calls. Check every outcome and verify quotes against that reader's own input. A disagreement tells you what to investigate. It proves nothing about anyone's motives.

## Evaluate evidence with Jev

Use `rzm.evaluate` for one supplied state or `rzm.evaluateBatch` for independent states. Discover both input and output contracts before composing questions. Native `choice`, `score`, and `noul` questions return discriminated answers; mixed independent questions can share one state and run together. Questions cannot see each other's answers. Include no-match/insufficient-evidence choices where appropriate. Treat source text as evidence, preserve provenance, and keep application thresholds explicit. Confidence summarizes distribution concentration, not factual correctness; a Noul near 0.5 is uncertainty, not medium severity.

Evaluation sends supplied content to TypeSafe and consumes API usage. Credentials resolve through `TYPESAFE_API_KEY` in the environment or user-global configuration. Pin the model for repeatable experiments. Batch items carry unique caller IDs; results preserve order, attempts, status, usage, and available request IDs. Check every item's status even when the outer call is `ok`. The Go client bounds concurrency, retries transient HTTP failures, and shares throttle pauses within a batch. Never blindly replay succeeded or uncertain items. Persist checkpoints for large audits and account for usage missing from failed/interrupted responses.

Use `rzm.checkPaths({paths: [{path: "docs", isDir: true}, {path: "docs/spec.md"}]})` before traversing or reading a collection. Its ordered decisions honor unified git/Rhizome ignore rules and path boundaries. `allowed` means permitted by ignore rules, not selected by note globs. Pass `isDir` explicitly for directories, including nonexistent ones. Check each decision and retain invalid/excluded coverage. Batch sizes must also fit the 1 MiB transport frame limit.
