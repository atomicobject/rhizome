# Areas: the Regions Above Concepts

Use this reference to read, create, evolve, or refresh `Area` notes: the 5 to 6 regions (and their sub-areas) that sit above concepts so people can see the whole KB at several levels (SPEC-0145).

An Area note holds **judgment only**: its title, parent, concepts, domain tags, an agent-written summary, cited findings, and three stamps. Everything else (members, counts, staleness, "since this summary") is computed live from the index on every read, so numbers never wait for a maintenance run and nothing derived is ever written to a note.

## 1. Who May Change What

| Change | Who |
| --- | --- |
| `## Summary` and `## Findings` text, `summarizedAt`, `rewrittenAt`, `patches` | Agents, only through `areas.mjs apply` |
| Create, retitle, re-parent, split, or merge areas; change `concepts` or `domains` | Agents, only through `areas.mjs evolve` (§3), without asking first. Report every structural change afterward |
| `pin`, `products`, and the `audience` of an existing area | A person. Change these only when asked |

A person may edit any Area note directly. Treat their structure as a decision: build around it, and undo it only when they ask.

## 2. Membership

An assertion is a member of an area when it links or is linked by one of the area's `concepts` (either direction), or carries one of its `domains` tags exactly (frontmatter `tags:` on the assertion). An area counts its own members plus all its descendants' members, each record once. Membership is many-to-many: there is no primary area. A view that draws a record once uses its display home, the deepest area containing it (ties go to the lowest area id). Links in `## Findings` never count toward membership.

## 3. Create and Evolve the Structure (mutation gate)

Ingest, curation and the weekly task all run this pass, including on a KB with no Areas yet. Skip it when asked only to read, preview or review.

1. Run `rzm index`, then `node .rhizome/modules/kb/scripts/areas.mjs structure`. A topic is a Concept or a `domain/<slug>` tag; other tags never appear here. The command prints the current tree, the `unplaced` topics with their claim counts, the `unfiled` total, and `proposals` for crowded or overlapping areas.
2. Decide the smallest change that gives every durable topic a home:
   - **Place** an unplaced Concept or domain tag in the area whose subject contains it. Use a second area only when the topic is genuinely part of both.
   - **Create** an area when two or more related topics fit no existing area, or one topic is clearly its own region. For a KB with no Areas, group what exists into a few broad regions and grow toward 5 to 6. Two well-supported regions beat six thin ones, and a KB with a single topic needs none yet. A KB without Concepts can build its areas from domain tags alone.
   - **Split** an area by adding child areas and moving its Concepts into them when `proposals` calls it crowded or its topics no longer share one summary. **Merge** siblings that cover the same subject. Never empty an area by moving its topics out: merge it instead.
   - Leave the rest alone. People navigate by this map, so never rename or regroup for wording or symmetry. A topic with three or more claims always needs a home, or the weekly check keeps asking. Leave a thinner one-off unplaced and say so.
3. Name areas for the subject in the KB's own vocabulary. An area over mostly restricted claims takes `"audience": "team"` when you create it. In a multi-product KB, group topics that belong to one product together and name that product in the title. An area's members come only from its topics, so `products` on an Area never keeps another product's claims out of its text. Never put a restricted fact in a title.
4. Write the batch to a file outside the repository and apply it:

   ```json
   {
     "areas": [
       {"area": "areas/area-billing.md", "title": "Billing", "parent": "areas/area-system.md", "addConcepts": ["concepts/invoicing.md"], "addDomains": ["domain/billing"]},
       {"area": "areas/area-system.md", "removeConcepts": ["concepts/invoicing.md"]}
     ],
     "merge": [{"from": "areas/area-payments.md", "into": "areas/area-billing.md"}]
   }
   ```

   ```bash
   node .rhizome/modules/kb/scripts/areas.mjs evolve --input <file.json>
   ```

   A path that does not exist creates that area. Put it directly under `areas/`; `parent` places it in the tree. Fields you leave out stay as they are. The command checks the whole batch before writing, and refuses cycles, unknown Concepts, name collisions, product leaks, merging away an area that is pinned, named in another Markdown, HTML, YAML or canvas file, or holds anything beyond a plain summary and one-line findings, changes to `pin` or `products`, client areas over only restricted claims, and any change that would leave a placed topic without a home. It also refuses to create an area Rhizome would not index: run the command it names, then the batch. Fix what `problems` names and run it again. Rerunning an applied batch changes nothing.
5. Run `rzm index`. The text of every path in the result's `refresh` list is now due. Ingest (§6) and the weekly task refresh those paths in their own next step. Otherwise refresh them now, in order (§5 steps 2–5, with `packet --area <path>`). `evolve` marks those areas due for a rewrite, so an interrupted run resumes from the next check.

An Area note looks like this:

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

When a person writes one by hand, name the file by its id, `areas/area-<slug>.md` (sub-areas may sit in folders, such as `areas/system/area-billing.md`). Never give it the same file name as a concept: a shared name makes every `[[slug]]` link ambiguous, and claims linking that concept silently drop out of membership. Link concepts by path.

## 4. Read Live Area Facts (fast, read-only)

One code-mode call returns every area's members, breakdowns, badge, failing findings, and maintenance score:

```bash
rzm agent code execute --input '{}' < .rhizome/modules/kb/scripts/reads/areas.js
rzm agent code execute --input '{"area": "areas/area-system.md"}' < .rhizome/modules/kb/scripts/reads/areas.js
```

The second form adds kind, confidence, and period breakdowns, related areas, the "since this summary" delta (new member claims and their sources, cited claims edited, superseded, or withdrawn since `summarizedAt`), and each finding's check. New claims count by calendar day: one created later on the summary's own day joins the delta only after the next summary. Counts listed in `truncated` hit the engine's group limit and are lower bounds: say so. Restricted members (sensitivity `team-only`, `leadership`, `internal`, `confidential`, `restricted`, or `private`) are counted and reported as `restricted`; never quote them for a `client` area. Ordinary questions about the KB never need the maintenance commands below.

## 5. Maintain Area Text (mutation and audit gate)

The weekly `kb/areas` task (team scope, `every: 7d`) runs `areas.mjs check` for free and only starts an agent when an area's text is due for a refresh or a topic with three or more claims has no area. Its prompt runs §3 and then these steps, which also work by hand:

1. `node .rhizome/modules/kb/scripts/areas.mjs check` prints `{needed, summary, context}` with every area ranked and each signal: citation rot (a failing finding, a hard trigger), missing summary, churn since `summarizedAt` relative to size, `patches` since the last rewrite, unfiled pressure, and sibling overlap, weighted toward top-level areas. Overlap ranks areas but never makes one due by itself. An area with no current claim its audience can see is never due; the context lists it under `Structure to review` instead.
2. `node .rhizome/modules/kb/scripts/areas.mjs packet --top 5` emits one bounded packet (under about 4,000 tokens) per area to refresh. Every area with no summary that holds a claim its audience can see is included regardless of `--top`, which caps only already-summarized areas. The top-level `selected` array is the run's order, **leaves first**, and `packets` follows it. Each packet holds live stats, current text, failing findings, up to 30 member claims (headline, an `excerpt` of the prose, `kind`, `confidence`, `validFrom`, id), child summaries for a parent, and `semanticMisfit` when semantic search works. `--area <path>` packets one area. Restricted claims are left out of `client` packets, and superseded or withdrawn claims out of every packet.
   - `selection` names the rule that chose the claims and `of`, how many candidates there were. A `patch` lists claims created or updated since `summarizedAt` first (marked `changed`), newest first. A `rewrite`, and the rest of a patch, samples round-robin across the area's concepts and domain tags, balancing kinds with a double share for decisions and risks, and puts decisions, risks, and validated claims first, newest first within each.
   - A client parent's child shows `summaryWithheld` in place of its summary when that text may rest on claims the audience can no longer see. Refresh the child first. If it has nothing left to cite, leave it out and report it. An area's own `text` is `withheld` for the same reason: write it from the packet's claims without opening the note.
   - `childrenNote` appears when the area's children were refreshed earlier in the same run: their `summary` in the packet is stale or empty, so use the summaries just applied.
3. Write 2 to 4 summary sentences and 3 to 5 findings, each citing member claims as wikilinks. A `patch` packet keeps what still holds and folds in the changes; a `rewrite` packet (after 4 patches, for a missing summary, or the one rotating quiet area per run) writes from the packet's claims as primary evidence. A parent summarizes from its children's summaries.
4. `node .rhizome/modules/kb/scripts/areas.mjs apply --area <path> --input <file.json>` (add `--rewrite` for a rewrite) with `{"summary": "...", "findings": ["..."]}`. It refuses findings that fail verification and sets the stamps itself. Never edit stamps by hand.
5. `node .rhizome/modules/kb/scripts/areas.mjs verify` (or `rzm kb areas-verify`) checks every finding and exits non-zero when one fails. It prints `{ok, failing, areas}` with only the failing areas and findings; add `--full` for every area and finding. Run `rzm index` first if it flags text you just applied. An area with nothing left to cite keeps failing until it gains claims or is merged: report it and finish.

| Verify reason | Meaning |
| --- | --- |
| `uncited` | The finding cites no claim |
| `unresolved` | A link does not resolve to an assertion |
| `not-member` | The cited claim is not a member of the area or a descendant |
| `withdrawn`, `superseded` | The cited claim was withdrawn or superseded, by its `status` or a link |
| `edited` | The cited claim changed after `summarizedAt` (same id, newer `updatedAt`) |
| `not-wikilink` | A `client` area's summary or findings may link to a note other than by a plain wikilink: a Markdown link, an HTML tag, or `[brackets]` in a note that defines links. Use wikilinks, and drop the rest |
| `restricted` | A `client` area links to a restricted claim, in its findings or anywhere else in the note |

## 6. After Ingest

Evolve the structure and refresh affected Areas now, even when the weekly check says nothing is due. This includes the first ingest into a KB with no Areas. Weekly review revisits accumulated patches and looks across sources for patterns, contradictions and structural improvements.

1. Run §3 once for the whole ingest, after its claims are indexed. Start with the Concepts and domain tags the new evidence touched, and place whatever it left without a home. Restructure existing areas only where this evidence calls for it.
2. Build one list of paths from §3's `refresh`, every batch's `touchedAreas` and the assertions' former and current membership (§2). Swap any area merged away for the one it merged into, include all parents and deduplicate. In a bounded inline code-mode read, query just the affected assertions' `memberConcepts { path }` and `tags`. Match these against Area `concepts { path }` and `domains`, then follow `parent { path }`. Keep only in-scope paths. Never infer coverage from a missing or empty batch hint.
3. Work leaves first. Run `node .rhizome/modules/kb/scripts/areas.mjs packet --area <path>` for each, with a fresh index after child writes. Follow §5 steps 3–4. Use the packet's mode. Revise the summary and findings wherever the evidence changes them, even when the new claim was already attached. Use only audience-safe evidence, including visible children. Never carry restricted material from the transcript or a team child into client text.
4. Reuse still-supported findings. If a packet omits an affected assertion, check its current membership, status and sensitivity before relying on it. Use fewer findings when the evidence is thin. With no eligible citations, report the gap instead of stamping a refresh. Skip identical text only if verification is clean and the summary is current.
5. Run `rzm index` after writes and `node .rhizome/modules/kb/scripts/areas.mjs verify --area <path>` for each target. Fix failed citations before reporting completion. Report the areas you created, changed or merged and why, plus any topic you left unplaced.
