# Code mode

`rzm agent code execute` runs a JavaScript function body with an `rzm` client already connected to this vault. Sandbox recovery, schema limits, spill files, saved-script input and model calls are in [code mode details](code-mode-details.md).

## Plan the first read

Use the direct CLI for one lookup: `rzm graphql '<query>'` prints `{data, errors, extensions}`. For a multi-step question, write one inline `rzm agent code execute <<'JS'` program that returns the evidence needed to answer. Ask what you would do with each likely result and put predictable follow-ups in the program. Leave a new model round for a material ambiguity, changed scope or missing evidence that requires judgment.

- **Known note and updates.** In one execution, discover links, select distinct paths, then read the original and decisive updates together. See the [worked example](skill-authoring.md#follow-references-in-one-model-round-trip). For small known paths, call `rzm.files` directly.
- **Structured question.** Put compatible roots and cheap relations in one GraphQL query. Feed returned IDs into one detail batch. Include the observations that could overturn the apparent answer, even if the question sounds like a simple status check.
- **Independent sources.** Ask the host for independent authorized reads in the same turn. Keep connector access with the host. Within code mode, use `Promise.allSettled` when one failure should leave the other result usable. A file batch beats a promise per file.
- **Fixed contract.** Reuse a suitable recipe, audit, audience filter or validated writer. See `references/skill-scripts.md`. Keep question-specific selection inline.

Top-level `await` and `return` work. Use dynamic `await import("node:fs")`, never `require()`. The body can also come from `--code '<body>'` or a file on stdin, and reads `--input '<json>'` as `input`. Node.js must be on PATH.

Skip the session for 1–2 stateless reads. Start or reuse one with `rzm agent start --intent "<task>"` and pass `--session-id` only for multi-turn work, session context or cross-call dedupe.

A known recipe ID is ready to run: `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` (note plural `inputs`, unlike CLI `--input`). Skip discovery for a known query, and use the inputs and result paths a domain skill already supplies. Look up identity only when the question selects a configured person.

### Decide what else to read

Reuse results for the same scope, revision and time window. A citation needs a stable path or ref and a deciding passage. Preserve line numbers when required so you can cite without a second read.

Keep a small selected record whole when sampling would cost another turn. For a long record, number lines before filtering with `content.split(/\r?\n/).map((text, i) => ({ line: i + 1, text }))`. Keep the original terms alongside the current state: the first or last lines alone can lose either one. Select dated passages about the specific item, its unresolved prerequisites, contrary evidence and direct delivery, with their attribution, links and locators. Include the later update separately. Progress on another item cannot close this one. Stop when the evidence supports the answer, even if unrelated material remains unread.

- Start with a known ID, path or symbol. For a topic, search two phrasings and check exact names. Use the graph to find an authoritative source, a counterexample or a later decision. Keep a visited set for cycles and distinguish independent origins from retellings.
- Limit work before projecting output. Filter, sort and bound indexed fields first, then batch only selected refs and skip empty batches. Pulling `content`, `workspace` or `locator` across a collection can open every file before a JavaScript slice runs.
- When the next step is predictable, collect IDs from the first result and query the relevant edges in the same script. Join by canonical ref, or by path for whole files. Keep distinct records in the same file separate. Reserve room for later corrections and conflicting evidence before sampling.
- For counts use indexed `groupCounts` when possible. Check `truncated`, the grouping key and population. When counting across pages, resolve each root's coverage first (`references/ontology-usage.md`). A ranked tail is acceptable for examples but cannot prove absence.

## Query structured records with GraphQL

`rzm.graphql(query)` runs a query, and so does `rzm.ontologyQuery({ query, variables })`; they are one method and take either form. `payload` is `{data, errors, extensions}`, also when the query never ran: read `payload.errors[].message` for the reason. A failed root leaves the others' data in place.

**Explore an unfamiliar graph.** Use `rzm agent ontology-query-schema --map --about "release"` or `await rzm.ontologyQuerySchema({map:true, about:"release"})`. Drop the term for an overview or use `type` for an exact match. Adapt `payload.map.types[].example` from a preview or selected type to the local fields. For a filterable key, run `lookup` with `variables: {key: "…"}` and require one match. Use its canonical ref, or nest the neighborhood on the root in that query. For exact arguments and field types, `rzm.ontologyQuerySchema({ types: ["Project", "Decision"] })` returns their definitions, and `depth: 1` adds directly related types. Reuse a fragment while its schema is current.

Schema links describe possibilities; a neighborhood covers indexed edges only. The map groups links by which type declares the field. For a neighborhood use the row's `direction` when present, even if it differs from the group. Read `typedOnly` links through the declared fields.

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

**Explain an expensive read.** Pass a live type name as `type`, then match the intended filters and selected fields. Residual filters may require examining candidates after the indexed lookup. Skip the plan for a familiar lookup.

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
| Did we check every match? | Follow each alias in `extensions.typedRoots` through its next offsets. At an unknown candidate bound, retry after indexing on `source_unavailable` or narrow/partition the query. Report any uncovered scope. |

Put filters, sorting, `semantic:`/`text:` matching, field selection and 1-hop related records (`neighborhood`, `localGraph` or typed relations) in GraphQL. Use JavaScript to coordinate calls, hydrate selected bodies with `rzm.files`, join and project. Put compatible roots in one operation: up to four groups can run concurrently, and roots sharing the metadata inventory (including typed `find:`) run in sequence. Conceptual or untyped content across notes and code uses `rzm.semanticQuery`; symbol and reference evidence uses the code operations.

For open-ended questions over typed notes, prefer `semantic:` on a typed root, the notes-only `search(query:)` root or `rzm.semanticQuery` over a narrow lexical filter, which can return 0–1 hits when wording varies. Keep `text:` and `filters:` for exact identifiers and structured constraints. Without embeddings a `semantic:` root returns an error and no rows, so put a `text:` root beside it. Return warnings and degraded-lane status rather than treating a thin lexical result as empty.

Select fields shared by all results on an interface root, including `title`, `path` and `ref`. Put fields of one concrete type inside `... on ConcreteType { ... }`; `__typename` identifies the type. Names below are illustrative; use the current vault's.

```js
const q = await rzm.graphql(`{
  project(first: 20, filters: {field: "status", op: in, value: ["active", "paused"]}, sort: {field: "updatedAt"}) {
    title path updatedAt
    decisions { title summary }
  }
}`);
return q.payload;
```

Preserve `errors` and `extensions.typedRoots` with the selected data, and continue pagination when the question needs the complete set. When native `@neighbors` edges cover only a subset of authored references, `workspace { fields { name links { value resolved ref { ref } } } }` returns authored field links with their resolution status.

To revisit a team's earlier conclusion, follow its links outward and check for later evidence: see the [worked example](code-mode-details.md#revisit-a-teams-working-conclusion).

## Runtime access and sandbox recovery

`runtime_access_denied`, or a raw `Operation not permitted`, `permission denied` or `read kern.boottime` failure, means the shell's sandbox blocked the local connection to this repository's own Rhizome process. Use the host's per-command permission mechanism for just the blocked command and keep its read/write boundary. Repeating the unchanged command or raising the timeout will not grant access. Preserve successful reads. For a possible partial write, check the target before retrying. A repository trust refusal is separate: do not grant trust to repair runtime access. [Code mode details](code-mode-details.md#recover-runtime-access) covers how to justify the request, delegated workers and the sandbox settings.

## Discover operations

Use `rzm agent code surface --about "file"` to find methods by name, summary or effects. Drop the filter for the whole inventory. Check effects before invoking a method. An unknown method's error names the closest real ones. Fetch unfamiliar input contracts together:

```bash
rzm agent code describe --operation queryRecipe --operation semanticQuery --schema input
```

Use `--schema output` to inspect payload shapes, or omit `--schema` for both. Code operations such as `codeSymbol` and `codeReferences` take `{ symbol }` and need no describe. A wrong field name fails fast with the field named, so for a flat input one corrected call is usually cheaper than a describe.

## Read an outcome

Every call resolves to `{ ok, exitCode, payload, stdout, stderr, diagnostic }`. `payload` is the structured result, or text for a string payload. `ok: false` with a payload is a domain failure and still evidence. Invalid input, cancellation, timeouts and transport faults throw a `CodeModeError` with `code` and `message`. When one call may throw but earlier evidence should survive, use `try/catch` or `Promise.allSettled`, and inspect fulfilled `ok: false` results as well as rejections.

Check the operation's `ok`, not just the script's outer `ok` or the exit status. A partly failed query returns data with errors and `ok: false`; qualify the retained data. Preserve `diagnostic.code` and `stderr` on failure. The envelope's `diagnostics` may carry `outcome_evidence` even after a successful script: it summarizes observed failures, partial pages, omissions and writes. Verify uncertain writes before retrying.

Warnings, `truncated`, `remaining`, `continuationToken` and lane status live inside `payload`: a partial result is not proof that nothing else exists. Typed query pagination is `payload.extensions.typedRoots[responseAlias]`; follow `nextOffset` when `hasMore` is true. A recipe run nests one level deeper, under `payload.result.data`, `.errors` and `.extensions`, beside its definition. Project what you need from it instead of printing the definition.

### Size output, then read the spill

1. **Project first.** Query only the fields the answer uses, strip boilerplate in JavaScript, and never return raw discovery catalogs or the same hits under two keys. When the answer needs prose from the top hits, fetch those bodies inside the same script with batched `rzm.files({ inputs: topPaths, includeContent: true, budgetChars })`. A longer result with the deciding passages can save several turns.
2. **Up to 6 KiB prints inline** as `{ ok, result }`. For many flat rows with identical keys, `--table` prints `{format:"table", columns, rows}` under `result` when that saves space.
3. **Larger results go to a file.** Shells cut long output, which loses counts and warnings. Stdout then carries a summary with `spilled: true`, `outputFile` and `preserved` (warnings, errors, coverage, omissions). The file holds the whole envelope, so your value is under `.result`. Read it by line range or with `jq`; do not rerun the script.

Redirect stdout to a file, or pass `--inline`, when a program parses the whole result. `--output-file <path>` writes it to a chosen path.

## Four shapes that cover most work

**1. Search by meaning and by words, then read the top notes.** Adapt the root, fields and paragraph terms to the question and live schema.

```js
const selection = `{ title path score neighborhood(direction: BOTH, first: 6) { truncated edges { relation target { notePath } } } }`;
const q = await rzm.graphql({
  query: `query($topic: String!, $words: String!) {
    ranked: project(semantic: [$topic], first: 12) ${selection}
    worded: project(text: $words, first: 12) ${selection}
  }`,
  variables: { topic: "how team members use notes and email", words: "notes email" },
});
const rows = [...(q.payload?.data?.ranked ?? []), ...(q.payload?.data?.worded ?? [])];
const paths = [...new Set(rows.map(r => r.path))].slice(0, 6);
const read = paths.length ? await rzm.files({ inputs: paths, includeContent: true, budgetChars: 24000 }) : undefined;
const files = new Map((read?.payload?.files ?? []).map(f => [f.path, f]));
return {
  matches: paths.map(path => {
    const { title, score, neighborhood } = rows.find(r => r.path === path);
    const { content, contentTruncated, contentOmittedReason } = files.get(path) ?? {};
    const paragraphs = content?.trimEnd().split(/\r?\n\s*\r?\n/);
    const excerpts = paragraphs?.filter((p, i) => /email|pending|blocked|revers/i.test(p) || i === paragraphs.length - 1);
    return { title, path, score, neighborhood, excerpts, clipped: excerpts?.length < paragraphs?.length, contentTruncated, contentOmittedReason };
  }),
  found: rows.length, errors: q.payload?.errors, coverage: q.payload?.extensions,
  readFailed: read && !read.ok ? read.stderr : undefined,
  remaining: read?.payload?.remaining, warnings: read?.payload?.warnings,
};
```

**2. Fan out in bounded batches, return one table.** `Promise.all` overlaps compatible reads. The client runs 8 calls at once and rejects with `queue_full` when 32 are queued, so batch data-dependent fan-outs. Mutations take exclusive access, and after a connection writes, its typed reads see the write. When reverse fields connect the records, one nested query usually beats many calls. Keep `coverage` and `truncated` in the row: a capped caller list is not a count.

```js
const symbols = ["CallJSON", "CallCodeLocal", "Execute"];
const results = await Promise.all(symbols.map(symbol => rzm.codeReferences({ symbol })
  .catch(error => ({ ok: false, stderr: String(error) }))));
return results.map(({ ok, payload, stderr }, i) => ({
  symbol: symbols[i], ok, failure: ok ? undefined : stderr,
  status: payload?.status, coverage: payload?.coverage, truncated: payload?.truncated,
  definitions: payload?.definitions?.map(d => `${d.path}:${d.startLine}`),
  callers: payload?.callers?.length ?? 0, warnings: payload?.warnings,
}));
```

**3. Run a recipe, then follow up on its rows.** A failed follow-up is part of the answer.

```js
const run = await rzm.queryRecipe({ op: "run", id: "subsystem-guidance-notes" });
if (!run.ok) return run;
const { data, errors, extensions } = run.payload.result;
const oldest = (data?.referenceDoc ?? []).slice(0, 3);
const notes = oldest.length ? await rzm.files({ inputs: oldest.map(r => r.path), includeContent: false, includeBacklinks: true }) : undefined;
return {
  oldest: oldest.map(({ path, lastVerified }) => ({ path, lastVerified })), errors, coverage: extensions,
  backlinks: notes?.payload?.files?.map(f => ({ path: f.path, count: f.backlinks?.length ?? 0 })),
  readFailed: notes && !notes.ok ? notes.stderr : undefined, remaining: notes?.payload?.remaining,
};
```

**4. Search notes and code compactly, then read only the top hits.**

```js
const search = await rzm.semanticQuery({ queries: ["how does code mode execute scripts"], compact: true, limit: 5 });
if (!search.ok) return search;
const sources = search.payload.compact?.sources ?? [];
const paths = [...new Set(sources.map(s => s.path))].slice(0, 3);
const read = paths.length ? await rzm.files({ inputs: paths, includeContent: true, budgetChars: 24000 }) : undefined;
return {
  ranked: sources.map(({ ref, path, score }) => ({ ref, path, score })),
  files: read?.payload?.files?.map(({ path, content, contentTruncated, contentOmittedReason }) =>
    ({ path, preview: content?.slice(0, 450), clipped: content?.length > 450, contentTruncated, contentOmittedReason })),
  readFailed: read && !read.ok ? read.stderr : undefined, remaining: read?.payload?.remaining,
  warnings: search.payload.warnings, lanes: search.payload.lanes?.filter(l => l.status !== "ran"),
};
```

## `rzm.files` dedupe and truncation pitfalls

- **Omissions are silent unless you check them.** A file can carry `contentOmittedReason` (`budget`, `deduped` or a read error) or `contentTruncated: true`, and `remaining > 0` counts files not returned. Compare requested paths with returned entries too: a path can be missing with zero remaining.
- **With `--session-id`, a body is sent once per session**, even if an earlier script projected it away. It then comes back as `contentOmittedReason: "deduped"`, which does not mean an empty file. Pass `dedupe: false` to read it again.
- **`budgetChars` is shared by all files in the call.** Before slicing lines from a large file, check that it was not truncated and that `lines.length` reaches the end you need. Otherwise reread it with a larger budget or read the line range directly. `continuationToken` advances to unread files, not to more of a truncated one.
- **Do not loop over raw transcripts.** Fetch a large source once and return a digest, use a session, or read exact line ranges with the harness's file read.

## Limits and authority

- The whole execution defaults to 30 seconds; `--timeout 8h` supports long audits (maximum 24 hours). A longer `--timeout` also raises each call's own deadline, up to 5 minutes; pass `{ timeoutMs: 120000 }` as a second argument to set one call's. A deadline error names the calls that finished and the ones still waiting.
- Variables do not survive between executions; the session id does. Do not build a long-lived driver process around editing or testing steps.
- Return a JSON-serializable value. `console` output is diagnostic only.
- Writes need `--read-write` plus the operation's own apply controls and the task's authorization. Plan-only operations stay plan-only. A cancelled or failed write is not rolled back: inspect state before retrying.
- Scripts run with your host permissions. This is not a sandbox.
