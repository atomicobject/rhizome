# Areas: the Regions Above Concepts

Use this reference to read, author, or maintain `Area` notes: the 5 to 6 regions (and their sub-areas) that sit above concepts so people can see the whole KB at several levels (SPEC-0145).

An Area note holds **judgment only**: its title, parent, concepts, domain tags, an agent-written summary, cited findings, and three stamps. Everything else (members, counts, staleness, "since this summary") is computed live from the index on every read, so numbers never wait for a maintenance run and nothing derived is ever written to a note.

## 1. Who May Change What

| Change | Who |
| --- | --- |
| `## Summary` and `## Findings` text, `summarizedAt`, `rewrittenAt`, `patches` | Agents, only through `areas.mjs apply` |
| Create, delete, rename, or re-parent an area; change `concepts`, `domains`, `pin`, or `audience` | A person. Agents propose these and never make them |

Split, merge, and new-area ideas (too big, sibling overlap, unfiled claims) go in your report as proposals for a person.

## 2. Membership

An assertion is a member of an area when it links or is linked by one of the area's `concepts` (either direction), or carries one of its `domains` tags exactly (frontmatter `tags:` on the assertion). An area counts its own members plus all its descendants' members, each record once. Membership is many-to-many: there is no primary area. A view that draws a record once uses its display home, the deepest area containing it (ties go to the lowest area id). Links in `## Findings` never count toward membership.

## 3. Authoring an Area (a person's job, or an agent at a person's request)

Name the file by its id, `areas/area-<slug>.md` (sub-areas may sit in folders, such as `areas/system/area-billing.md`). Never give an area note the same file name as a concept: a shared name makes every `[[slug]]` link ambiguous, and claims linking that concept silently drop out of membership. Link concepts by path.

```markdown
---
id: area-system
title: The system
parent: "[[area-platform]]"          # omit for a top-level region
concepts: ["[[concepts/order-intake]]", "[[concepts/billing]]"]
domains: [domain/system]
audience: client                      # client (default) or team
pin: {x: 0.2, y: 0.4}                 # optional, top-level areas only
---
## Summary

## Findings
```

Leave `## Summary` and `## Findings` empty: the weekly task fills them. Areas above about 1,500 members or 12 direct concepts show a "too big" flag; a person decides whether to split them. A KB without `areas/` keeps working, and the area views explain how to add the first ones.

## 4. Read Live Area Facts (fast, read-only)

One code-mode call returns every area's members, breakdowns, badge, failing findings, and maintenance score:

```bash
rzm agent code execute --input '{}' < .rhizome/modules/kb/scripts/reads/areas.js
rzm agent code execute --input '{"area": "areas/area-system.md"}' < .rhizome/modules/kb/scripts/reads/areas.js
```

The second form adds kind, confidence, and period breakdowns, related areas, the "since this summary" delta (new member claims and their sources, cited claims edited, superseded, or withdrawn since `summarizedAt`), and each finding's check. New claims count by calendar day: one created later on the summary's own day joins the delta only after the next summary. Counts listed in `truncated` hit the engine's group limit and are lower bounds: say so. Restricted (`team-only`, `leadership`) members are counted and reported as `restricted`; never quote them for a `client` area. Ordinary questions about the KB never need the maintenance commands below.

## 5. Maintain Area Text (mutation and audit gate)

The weekly `kb/areas` task (team scope, `every: 7d`) runs `areas.mjs check` for free and only starts an agent when an area scores at or above the threshold. Its prompt follows these steps, which also work by hand:

1. `node .rhizome/modules/kb/scripts/areas.mjs check` prints `{needed, summary, context}` with every area ranked and each signal: citation rot (a failing finding, a hard trigger), missing summary, churn since `summarizedAt` relative to size, `patches` since the last rewrite, unfiled pressure, and sibling overlap, weighted toward top-level areas.
2. `node .rhizome/modules/kb/scripts/areas.mjs packet --top 5` emits one bounded packet (under about 4,000 tokens) per area to refresh. Every area with no summary is included regardless of `--top`, which caps only already-summarized areas. The top-level `selected` array is the run's order, **leaves first**, and `packets` follows it. Each packet holds live stats, current text, failing findings, up to 30 member claims (headline, an `excerpt` of the prose, `kind`, `confidence`, `validFrom`, id), child summaries for a parent, and `semanticMisfit` when semantic search works. `--area <path>` packets one area. Restricted claims are left out of `client` packets, and superseded or withdrawn claims out of every packet.
   - `selection` names the rule that chose the claims and `of`, how many candidates there were. A `patch` lists claims created or updated since `summarizedAt` first (marked `changed`), newest first. A `rewrite`, and the rest of a patch, samples round-robin across the area's concepts and domain tags, balancing kinds with a double share for decisions and risks, and puts decisions, risks, and validated claims first, newest first within each.
   - `childrenNote` appears when the area's children were refreshed earlier in the same run: their `summary` in the packet is stale or empty, so use the summaries just applied.
3. Write 2 to 4 summary sentences and 3 to 5 findings, each citing member claims as wikilinks. A `patch` packet keeps what still holds and folds in the changes; a `rewrite` packet (after 4 patches, for a missing summary, or the one rotating quiet area per run) writes from the packet's claims as primary evidence. A parent summarizes from its children's summaries.
4. `node .rhizome/modules/kb/scripts/areas.mjs apply --area <path> --input <file.json>` (add `--rewrite` for a rewrite) with `{"summary": "...", "findings": ["..."]}`. It refuses findings that fail verification and sets the stamps itself. Never edit stamps by hand.
5. `node .rhizome/modules/kb/scripts/areas.mjs verify` (or `rzm kb areas-verify`) checks every finding and exits non-zero when one fails. It prints `{ok, failing, areas}` with only the failing areas and findings; add `--full` for every area and finding. Run `rzm index` first if it flags text you just applied.

| Verify reason | Meaning |
| --- | --- |
| `uncited` | The finding cites no claim |
| `unresolved` | A link does not resolve to an assertion |
| `not-member` | The cited claim is not a member of the area or a descendant |
| `withdrawn`, `superseded` | The cited claim was withdrawn or superseded |
| `edited` | The cited claim changed after `summarizedAt` (same id, newer `updatedAt`) |
| `restricted` | A `client` area cites a `team-only` or `leadership` claim |

## 6. After Ingest

Refresh affected Areas now, even when the weekly check says nothing is due. Weekly review revisits accumulated patches and looks across sources for patterns, contradictions and structural improvements.

1. Build one list of paths from every batch's `touchedAreas` and the assertions' former and current membership (§2). Include all parents and deduplicate. In a bounded inline code-mode read, query just the affected assertions' `memberConcepts { path }` and `tags`. Match these against Area `concepts { path }` and `domains`, then follow `parent { path }`. Keep only in-scope paths. Never infer coverage from a missing or empty batch hint.
2. Work leaves first. Run `node .rhizome/modules/kb/scripts/areas.mjs packet --area <path>` for each, with a fresh index after child writes. Follow §5 steps 3–4. Use the packet's mode. Revise the summary and findings wherever the evidence changes them, even when the new claim was already attached. Use only audience-safe evidence, including visible children. Never carry restricted material from the transcript or a team child into client text.
3. Reuse still-supported findings. If a packet omits an affected assertion, check its current membership, status and sensitivity before relying on it. Use fewer findings when the evidence is thin. With no eligible citations, report the gap instead of stamping a refresh. Skip identical text only if verification is clean and the summary is current.
4. Run `rzm index` after writes and `node .rhizome/modules/kb/scripts/areas.mjs verify --area <path>` for each target. Fix failed citations before reporting completion. Report missing structure as proposals (§1).
