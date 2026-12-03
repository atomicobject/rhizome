# Failures and freshness

What a failed Rhizome call or an odd result means in an AO KB, and what to do next. Read when a Rhizome call fails or a result looks empty, stale, or wrong. Setup and repair belong to `ao-kb-setup`; this file says when to hand off.

## The launcher

- **Pinned version missing.** `rzm: installing Rhizome vX for this repo … 404 Not Found` (or `read kern.boottime: operation not permitted` in a sandbox) means the repository pins a Rhizome version that cannot be downloaded here. Name the pin as the failed layer and answer through AO's reads. The `rhizome` skill's installation and integration reference owns the repair: install the pinned release, or change the pin only after the user accepts that change.
- **Pin not trusted.** `repository is not trusted to select a Rhizome executable` means the checkout pins a Rhizome version and the person has not trusted it to choose one. Name that as the failed layer, answer through AO's reads, and ask the person to review the checkout and run `rzm trust` themselves; it needs their terminal, so never run it for them or bypass the pin.
- **Running app only.** When no CLI works but the app is running, the runtime answers read-only GraphQL at `POST <httpURL>/api/v1/graphql` from localhost, with `httpURL` in `.rhizome/runtime.json`. Never print that file whole: it holds a `controlToken`. Read the schema at `/api/v1/graphql/schema` rather than guessing fields.
- Read the launcher's version with `rzm --version`; there is no version subcommand.
- `runtime_access_denied` and other sandbox errors: follow the `rhizome` skill's code-mode reference.

## Readiness from `check.mjs`

Run `node .rhizome/modules/ao-kb/scripts/check.mjs` with `RZM` set; it needs no trust. It is the authority: saved manifests keep saying `ready` after config edits until a refresh, so never read them as readiness.

| Result | Meaning | Next |
| --- | --- | --- |
| `bindings.dependencies.rzm.ready: false`, rows say `dependency missing` | The check could not run `rzm` | Fix the launcher (above), rerun |
| `bindings.dependencies.uv.ready: false` | The model stage needs uv | Knowledge reads can continue; model reads use AO; offer `ao-kb-setup` |
| Knowledge or model bindings `stale` | Config, metamodel, registry, pin, product selection, or phase folders changed | `ao-kb-setup`: `refresh-bindings`, then the index wrapper |
| Bindings ready, `knowledgeIndexReady` or `indexReady` false | Files changed since the index wrapper last ran | `node .rhizome/modules/ao-kb/bindings/cli.mjs index` once, then recheck; still false: AO's reads for anything that depends on freshness |
| `ao_index_inputs_changed` | Files changed while the wrapper ran | Run the wrapper again once |
| `ao_refresh_locked` | A refresh or index run is in progress | Wait for it; never delete a lock with an owner |
| `ao_schema_unsupported`, or schemaVersion below 8 | AO's own `kb_query.py` refuses below 8; the starter reads 4 to 7 knowledge-only | Rhizome reads are ungated; say so, and say AO's migration is the way forward |

A knowledge-only shared account keeps `indexReady` and `modelReady` false by design; knowledge reads use `knowledgeIndexReady`.

## Odd results

| Symptom | Likely cause | Check |
| --- | --- | --- |
| Empty typed result | Wrong scope, untyped file, stale index, or an unmodelled relationship | `orient.js` for scope; `knowledge-schema.md` for what is typed; `check.mjs` for freshness |
| `Cannot query field … Did you mean …` | Guessed name | Introspect; `_` in a field is `_5f_` |
| `Unknown argument` on a root | Field passed as an argument | Use `filters` |
| `Cannot query field "aOKBModelRecord"` or `"aOKBModel_<kind>"` | The interface has no root | `__type(name: "<Interface>") { possibleTypes { name } }`; `inventory.js` lists them when given the interface |
| A model kind in YAML but not in the schema | Stale bindings, or a kind the pinned engine lacks | `ao-kb-setup`; a vault-local kind is AO's and the user's decision |
| A model file's records all missing | No `notes.includes` line for the file | Rerun `refresh-bindings` or the index wrapper, which add missing includes through `rzm`; if either reports `ao_note_includes_failed`, the check's `note includes` row names the entries to add |
| `semantic:` errors | No embedding provider | Use `text:` on the same root; label recall lexical |
| HTTP 503 `INDEX_INITIALIZING` | The runtime is starting | Wait and retry once |
| `node(ref:)` returns null for a model record or conflict entry the typed root lists | A runtime that started before `notes.includes` changed, or a build before PR #175 | Read it through its typed root with a `ref` filter; restart the runtime or update the app |
| "Publishing shared knowledge" keeps restarting | Files keep changing, so each receipt expires | Not a hang; it settles when edits stop |
| An action refuses as untrusted | The repository is not trusted | Scripts and file reads still work; the person runs `rzm trust` themselves |

## Debugging a ref

List the record from its typed root (`ref { notePath fragment }`), call `node(ref:)` with that exact string through the CLI and the running app, and compare. Compare `.rhizome/config.yml`'s change time with `startedAt` in `.rhizome/runtime.json`. `RZM_TRACE_GRAPHQL_NODE=1` traces each resolution step. A runtime bug is Rhizome's to fix; record it and keep working through typed roots.
