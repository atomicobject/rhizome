# Answering and evidence

How to answer questions about the KB, feed briefings and meeting prep, trace evidence, and assess impact, with Rhizome beside AO's required scripts. Read for `/ao-kb:query`, process briefing and meeting prep, kb-next follow-ups, readiness, tracing, impact, and any wording that leaves the team.

## What each AO skill still requires

| AO entry | Required AO reads | Rhizome adds |
| --- | --- | --- |
| `query` | `build_kb_index.js`, then `kb_query.py` (its evals check this); `derived` for current status; `decisions` for the log | Paraphrase recall, typed filters, recipes, `inventory.js` |
| process briefing | The briefing's own steps and prompts | `inventory.js` in place of reading every file's frontmatter |
| meeting prep | `build_kb_index.js`, `open_questions.py prep`, `open_questions.py answers` | `ao-kb-reverse-impact` on the questions worth asking |
| `kb-next` | `kb_next.py` and its ranking; nothing re-ranks it | Context only when asked a follow-up |
| readiness prompts | `phase-state.md`, `phases.md`, AO's verdict | `inventory.js` counts per layer, lens, or product as evidence |

## Merging Rhizome reads with AO's answers

1. Use Rhizome recall to find candidates `kb_query.py search` missed (different wording), then open each candidate before using it.
2. Take each claim's status from step 5's rows (`current` true, false, null). Present superseded claims as history, answered from their replacement. Treat `null` as unknown.
3. Take bands and basis lines from the same rows, as given.
4. Name disputes. Read the registry entry (`conflictEntry` fields) and `kb_query.py links <id> --rel contradicts` or `derived` for each claim the answer rests on. AO normalizes both directions, inverse aliases, and frontmatter; Rhizome's fields do not. Give both sides with their confidence and `validFrom`.
5. AO derives `current` and contradictions inside its index's sensitivity coverage. Say "within AO's index": an empty contradiction list means none indexed, not none in the vault.
6. In multi-product answers, prefix items with the product slug.
7. Cite the tool behind each number. Rhizome counts and AO counts differ in scope (archives, history, underscore files, product admission); an AO report quotes AO's.

## Product endpoints

AO's `links`, `derived`, and `questions` filter by ceiling, not by product, so they can return another product's records. In a product-scoped answer, check each endpoint: claims against step 5's rows (run with `--product`), and sources, concepts, and artifacts against `kb_query.py search --type <type> --json --limit 0 --product <slug>` or `kb_query.py get <id> --product <slug>`.

## Absence and counts

A ranked search, a capped list, or a page of results never proves absence. For "which X has no Y" or a count, check against AO's population for the same quantity: `kb_query.py` for claims, concepts, sources, and artifacts; `scripts/build-site metamodel` or the YAML for model rows; suggest-review's listing for submissions; the authored file for curation entries. Bound "ever" to records that still exist unless you check Git history.

## Tracing evidence

- Origin is `provenanceSource` when recorded, otherwise the first citation. Corroboration (`corroboratedBy`) is never origin.
- Keep citation order and repeats. A citation with no locator is document-only evidence.
- Raw passages: read `sources/_raw/<file>` directly, in a trusted or untrusted repository. Views read these and `.kb/index/kb-weights.json` through the files API first, and fall back to the `read-evidence` action, which allows only `sources/_raw/*.md` or `*.txt` and `.kb/index/kb-weights.json` and, like every action, runs only in a trusted repository. Both routes refuse those files when a symlink, the file or a folder above it, lies on the path: the files API route by the `resolvedPath` the file view then reports, the action by comparing the file's real location with the path asked for.
- An artifact's `supportValues` that resolve to no claim are "recorded but not resolved"; show their raw text.
- Model evidence: `ao-kb-model-to-evidence` returns the record's evidence field links in authored order. A value resolves by file stem, then `aoId`. A record citing a `decision` and no claim is decision-backed, not unsupported.

## Impact

`ao-kb-reverse-impact` gives one hop: incoming connections, citing artifacts, and model records resting on the claim. `scripts/build-site trace impact <id>` is AO's transitive view; use it for "what breaks". When the two differ, report both. Disclose `truncated` and any count above its `first` limit.

## Wording that leaves the team

Rhizome reads carry no sensitivity ceiling. Everything Rhizome or AO's unfiltered scripts return is team-only input: candidates, raw passages, conflicts, model records, basis lines, counts, dependents, and `open_questions.py` output.

- **Audience split off** (the default): re-read through `kb_query.py` with `--ceiling <class>` (`search`, `get`, `questions`, `links`) or build with `build --ceiling`. Use only visible claims' headline and statement and the relationships those reads return. A claim's full body can name a withheld claim in its Connections, and basis lines and counts can reveal withheld records, so they stay out. Say the audience split is not configured.
- **Audience split on** (`audience_split` true, `yes`, or `on` in `.kb/config/kb-graph.yaml`, or `KB_AUDIENCE_SPLIT=1`) **and a client audience:** client claims, wording, and relationships come only from AO's client graph, the `_site/` copy of `kb-graph.json`, after an AO build run in this session (an unchanged graph is not rewritten, so its date can be old) and a check that its `meta.audience` is `"client"` and `meta.ceiling` is at or tighter than the audience's class. Each claim must also pass the `--ceiling` read. Leave out wording that names a withheld record; the graph's scrubber removes ids and slugs but can leave a display title. If the graph is missing or fails these checks, give no client claims or relationships and say why.
