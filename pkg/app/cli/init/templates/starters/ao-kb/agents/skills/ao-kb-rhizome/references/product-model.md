# Product model

Reading the product model and its lenses through Rhizome, and where model changes go. Read for `/ao-kb:system-model`, `/ao-kb:definition`, model impact during process, and any question about model records.

## Reading

- Run `model-links.js` for connectivity: resolved and unresolved reference values per field (in a shared projection, a value naming another product's record counts as `outOfScope` instead, and one whose target kind could not be fully read counts as `membershipUnknown`, since its product is unknown; either link carries only the authored value, and `coverage` names the failed or incomplete read), records no other kind references (grouped by source kind and field, so "screens no flow references" reads `notReferencedBy["flow.v_screens"]`), and records citing neither a claim nor a decision. Pass `--timeout 3m`; it reads every model record.
- One record's links in and out: `model-links.js` with `record`, or `workspace { fields { name values links { … } } }` on its root.
- Evidence for a record, or the records resting on a claim: `ao-kb-model-to-evidence`.
- Kinds come from introspection (`orient.js` lists them with their origins). A product account can have `_product` and `_account` types for one kind; read both.
- Model file freshness: `AOKBModelFile.synced` against claims' `updatedAt` says only that knowledge changed since the file was synced. Missing dates are unknown.
- AO's own judgments stay AO's: `scripts/build-site metamodel check`, `unmodelled`, `expected`, `reasons why|where|impact`, `trace check`, and `model.py --check`.

## Writes go through AO

| Change | Route |
| --- | --- |
| Ordinary model edits during system-model work | Edit `artifacts/_assets/_model/*.yaml` with the harness's own edit tools, as the system-model skill directs, so AO's `model-check.py` hook runs; then `model.py --check` |
| A change envelope from a site tray (Copy or Export) | `envelope_route.py`, then `scripts/build-site apply <envelope>` (`--dry-run` first). Its allowlist is narrow: for a flow only `trigger`; it cannot triage follow-ups and nothing writes decision-log entries |
| Lens edits exported from the lens page | `build/import.py <file>.json` |
| Follow-ups | `follow_ups.py add` |
| `decisions.yaml` | Regenerated from the decision log by `kb-site decisions`; an edit there is lost |

Rhizome's edit paths never touch model YAML.

## When bindings need a refresh

| Change | Then |
| --- | --- |
| Rows added, removed, or edited | Normal indexing; rerun `check.mjs` (skill step 7) |
| Metamodel or project override, product registry or markers, site-engine pin, product selection, artifact phase folders | `ao-kb-setup`: `refresh-bindings`, then the index wrapper |
| A new model file | `refresh-bindings` compiles it and adds its `notes.includes` line (`ao_note_includes_added`); then run the index wrapper |

A kind present in YAML but absent from the schema means stale bindings, or a kind the pinned kb-site engine does not ship. Refresh first. If the engine lacks the kind, adding a vault-local kind to `.kb/config/metamodel.yaml` is AO's and the user's decision.

## Sites

AO's definition and pursuit sites are built by AO (`scripts/build-site build`). Rhizome's Knowledge experience is a separate set of views. Before a site build, Rhizome can report unresolved evidence, unresolved record links, and stale model files; the build, its ceiling, and its audience split stay AO's. `_site/` belongs in `.rhizome/ignore`.
