# Code mode details

The parts of [code mode](code-mode.md) that few tasks need.

## Recover runtime access

Code mode inherits the calling shell's permissions. A child agent or another provider can run under a different sandbox. When delegating after a denial, tell the worker which operation failed and which local access it needs. Select an authorized host mode that grants that access. A parent grant may cover only one command. Keep the worker's task and write scope unchanged.

If an existing `agent start` reports `runtime.state` of `access_denied`, retain the session and request access for the next runtime-backed command. Skip repeated starts and probes. A schema read can succeed without runtime access. A script can also return success after projecting away a failed operation. Check the returned `diagnostics` and each outcome. Managed execution records the first runtime denial there even when the script returns only selected fields. Retry only blocked reads after access changes. For a possible partial write, check the target before deciding whether to retry. A repository trust refusal is separate. Do not grant trust to repair runtime access.

For `runtime_access_denied`, use the host's per-command permission mechanism for the affected operation. Keep the operation's existing read/write boundary. Justify the request with the diagnostic's message, which states what the connection does: it reaches this repository's own Rhizome process on 127.0.0.1 with a per-run token, not a user credential, and sends nothing off the machine. Do not describe the connection as credential access or as sending vault content to a server. Describe external calls separately and only when the operation makes them: semantic search and reranking send text to the embedding provider, and `evaluate` sends its supplied content to TypeSafe. Each operation's contract states these effects. A raw `Operation not permitted`, `permission denied`, or `read kern.boottime` failure needs the same diagnosis. Increasing the timeout or repeating the unchanged command will not grant access.

A live runtime that is still preparing its projection keeps the read until it is ready or the operation deadline expires; code mode does not start a second writer for that pending read. Permanent capability or source-read errors return directly; retrying does not resolve disabled capabilities. An existing runtime needs a permitted local connection. Starting or recovering one can also need OS and filesystem access unavailable inside the shell sandbox. The desktop app can start the runtime, but cannot grant the shell network access. `rzm init` writes repository settings that let the sandbox reach the runtime on 127.0.0.1 while commands stay sandboxed: `sandbox.network.allowLocalBinding` in `.claude/settings.json` (Claude Code on macOS) and a loopback-only `rhizome` permission profile in `.codex/config.toml`, which Codex loads only for trusted projects. A command-line sandbox choice overrides that profile. When these settings are absent or overridden, request access per command as above. If access cannot be granted, report the failed layer and use `references/diagnostics.md` for offline evidence.

## Schema discovery limits

`rzm.ontologyQuerySchema` takes `type` or `types`. `depth` defaults to 0 and allows at most 2 hops; interface implementations and the inputs, enums and scalars an included definition needs come with it. A selection defaults to 32,768 schema bytes and at most 32 output types; `maxBytes` raises the byte budget up to 131,072. Definitions are kept whole, and a requested selection that cannot fit returns an error. When a budget stops expansion, `truncated` is true, `limitReasons` names the budget and `referencedTypes` lists the frontier to request next. Omitting both selectors returns the full schema.

## Spill files

A result above 6 KiB is written as indented JSON to a private file under `.rhizome/state/code-execute/`, which expires after 24 hours. `--max-stdout-bytes <n>` moves the threshold and `--max-stdout-bytes 0` means `--inline`. A redirect such as `> out.json` gets the whole result; one that also captures stderr in the same file still spills, because agent shells look like that. The summary is at most 4 KiB:

```json
{"ok": true, "spilled": true, "outputFile": "/vault/.rhizome/state/code-execute/20261207T120000.000Z-1a2b3c4d.json",
 "outputBytes": 41230, "outputLines": 980, "summary": {"type": "object", "keyCount": 4, "fields": {"matches": "[array: 12 items]"}},
 "preserved": {"warnings": ["lexical fallback"], "fileOmissions": {"count": 2, "items": [{"at": "$.files.payload.files[3]", "path": "notes/b.md", "contentOmittedReason": "budget"}]}}}
```

`preserved` repeats top-level `warnings`, `errors`, `error`, `coverage`, `truncated`, `outputTruncated`, `omitted`, `truncatedFiles`, `unembeddedCount` and `narrowingHint`. `fileOmissions` counts every `rzm.files` entry that was withheld or cut and every payload with `remaining > 0`, with a bounded sample. After a failure the summary also keeps `error` and `mayHaveExecuted`; when that is `true`, inspect state before retrying.

JSON keeps each string on one line, so a long note body becomes one long line. When the result is mostly prose, return short excerpts with locators and clipping flags. Use [the skill measurement workflow](skill-evaluation.md) to check whether extra bytes save a model round.

## Pass input to a saved script

A script kept as a file, such as one a skill ships in `scripts/`, takes its arguments from `--input '<json>'` or `--input-file <path>`. The script reads the parsed value as `input`, which is `null` when neither flag is given; a value that is not valid JSON fails before the script runs. Pass `--session-id <id>` only when continuing a multi-turn session.

```bash
rzm agent code execute --input '{"path": "Projects/Atlas.md"}' < scripts/subject.js
```

```js
const { path } = input ?? {};
if (!path) throw new Error('Pass --input \'{"path": "<note path>"}\'');
```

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

## Ask for independent interpretations

When the host permits model calls, `rzm.generate` can give separate readers different authorized evidence without sharing the first theory. This sends the supplied prompt to a configured provider and incurs usage. Check the provider, scope and data policy first. See `rzm agent code describe --operation generate --schema input`. Allow time for both the script and each call.

For example, have each reader reconstruct what one participant was told by a particular date. Select only that participant's passages. Ask the same neutral question and require refs, line numbers and exact quotes in the output schema. Use `Promise.allSettled` on a small number of independent calls. Check every outcome and verify quotes against that reader's own input. A disagreement tells you what to investigate. It proves nothing about anyone's motives.

## Evaluate evidence with Jev

Use `rzm.evaluate` for one supplied state or `rzm.evaluateBatch` for independent states. Discover both input and output contracts before composing questions. Native `choice`, `score`, and `noul` questions return discriminated answers; mixed independent questions can share one state and run together. Questions cannot see each other's answers. Include no-match/insufficient-evidence choices where appropriate. Treat source text as evidence, preserve provenance, and keep application thresholds explicit. Confidence summarizes distribution concentration, not factual correctness; a Noul near 0.5 is uncertainty, not medium severity.

Evaluation sends supplied content to TypeSafe and consumes API usage. Credentials resolve through `TYPESAFE_API_KEY` in the environment or user-global configuration. Pin the model for repeatable experiments. Batch items carry unique caller IDs; results preserve order, attempts, status, usage, and available request IDs. Check every item's status even when the outer call is `ok`. The Go client bounds concurrency, retries transient HTTP failures, and shares throttle pauses within a batch. Never blindly replay succeeded or uncertain items. Persist checkpoints for large audits and account for usage missing from failed/interrupted responses.

Use `rzm.checkPaths({paths: [{path: "docs", isDir: true}, {path: "docs/spec.md"}]})` before traversing or reading a collection. Its ordered decisions honor unified git/Rhizome ignore rules and path boundaries. `allowed` means permitted by ignore rules, not selected by note globs. Pass `isDir` explicitly for directories, including nonexistent ones. Check each decision and retain invalid/excluded coverage. Batch sizes must also fit the 1 MiB transport frame limit.

## Embed the client

Integrations that own a Node runtime can use `rzm agent code generate --operation <name> --output <dir>` for a typed ESM client. Agent scripts do not need it. In `rzm agent code describe` output, `schemaSelection` marks a filtered view while `contractHash` still identifies the full contracts.
