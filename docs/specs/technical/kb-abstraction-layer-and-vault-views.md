---
type: TechnicalSpec
id: SPEC-0145
aliases:
  - SPEC-0145
  - kb-abstraction-layer-and-vault-views
summary: "Adds a maintained abstraction layer to the kb starter (region Area notes holding judgment only, with membership, rollups and staleness computed on read), an engine grouped-count read (`groupCounts`) so views get totals without downloading rows, a citation checker, audience filtering, a weekly scored maintenance task, and four views on one outline read: Atlas, Boards, Strata and Structure."
spec-status: proposed
last-updated: 2026-12-23
---

# KB abstraction layer and vault views

## Summary

People need to look across a whole knowledge base at several levels: the big picture first, then the areas that matter, without reading every claim. Engagements run 12 to 24 months, about 2,000 sources and 50,000 claims ([[docs/design/vault-views/SCALE|SCALE.md]]). At that size nothing can be drawn or summarized one claim at a time, and the current KB views, which load every assertion in one `first: 5000` query, stop being complete around month 6.

This spec adds three things to the `kb` starter and one to the engine, following the council round 1 decisions ([[docs/design/vault-views/COUNCIL-R1|COUNCIL-R1.md]]):

1. **Region Area notes** above concepts. An Area note holds only judgment: title, parent, linked concepts, domain tags, an agent-written summary, cited findings and `summarizedAt`. Membership, rollups, staleness and the "since this summary" delta are computed on read from the index, so stats are live even when the text is stale.
2. **Upkeep by scripts, adjusted by agents.** A citation checker, audience filtering, and a weekly scheduled task whose model-free check scores areas so the agent rewrites only the top few. Ingest evolves the Area structure and refreshes affected summaries immediately. Weekly review looks for patterns across ingestions. Neither pass rereads the whole KB.
3. **Four views on one outline read.** Atlas and Boards (semantic), Strata and Structure (about the KB itself). They read area notes, small typed lists and grouped counts, and fetch rows only on demand.
4. **An engine grouped-count read.** `groupCounts` returns counts grouped by indexed field values, links, neighbors, tags and date buckets, with the same filters as typed roots, so totals for 50,000 claims never require downloading 50,000 rows.

## Goals

- A person opens Atlas on a 50,000-claim KB and sees regions, cities (concepts) and terrain (confidence) with live counts, without any "capped" notice and without any view downloading every claim.
- Every Area summary sits beside live, index-backed facts and a "summarized on DATE, N newer claims" badge.
- Keeping areas current costs a bounded, configurable amount per week, scaled by what changed, not by KB size.
- Structure (which areas exist, their parents, their concepts and tags) keeps up with the evidence without setup or approval. Agents create and evolve it during ingest, curation and weekly review, and report each change. A person can edit any area, and agents build around those edits (Drew, 2026-12-23).

## Non-Goals

- A platform `Area` interface shared across starters. It waits for a second consumer.
- A membership rule language, member fingerprints, cached rollups, per-item stored positions, or secondary-grouping entities. Lenses are group-bys on existing fields.
- Splitting or merging areas by rule or by embedding clustering. An agent judges structure from the evidence. Scripts only list candidates and validate the result.
- Tours (comp 10) and Orbits (comp 07, a matters view).
- Moving the existing KB views (Knowledge home, Concepts, Sources, Review) off `ORIENTATION_QUERY`. This spec adds the read that makes it possible; the migration is a follow-up.
- A vault-wide download of every claim headline.
- Any committed derived data (counts, fingerprints, layout caches).

## Key entities

- **Area**: a note at `areas/**/*.md` (type `Area` in the kb ontology). Frontmatter: `id` (`area-<slug>`), `title`, `parent` (a single `Area` link, `@display(role: PARENT)`), `concepts` (links to `Concept` notes), `domains` (tag names such as `domain/system`), `summarizedAt` (ISO timestamp the text was last written), `rewrittenAt` (last full rewrite from primary evidence), `patches` (count of text patches since `rewrittenAt`), optional `pin` (`{x, y}` in 0..1, honored for top-level areas only), optional `audience` (`client` by default, or `team`). Body: `## Summary` (2 to 4 sentences) and `## Findings` (3 to 5 list items, each citing one or more assertion notes with wikilinks).
- **Membership**: an assertion is a member of an area when it links or is linked by one of the area's concepts (either direction, per SPEC-0135 D1), or carries one of the area's `domains` tags. Membership is many-to-many and computed on read. An area's rollups count its own members plus its descendants' members, as distinct records. There is no primary area. A view that must draw a record once picks a display home (the deepest area containing it, ties broken by the lowest area id).
- **Outline**: the one read every view starts from. Area notes, concepts (≤ a few hundred rows), sources (paged), plus grouped counts. Rows of claims are fetched only for a selected area, concept or source.
- **Grouped count**: the engine read defined in US1.

## User Stories

### US1 - Totals from the index without downloading rows

- id:: ^SPEC-0145-US1
- summary:: A view or script asks the engine for counts of a type's records grouped by field values and gets them from the index in one bounded request.
- status:: satisfied

#### Acceptance Criteria

- GraphQL has a root `groupCounts(type: String!, by: [GroupKeyInput!]!, filters: [<the typed-root filter input>], first: Int = 1000, distinct: GroupKeyInput): GroupCountResult!`. `type` names any ontology type that has a typed root (note or embedded). `filters` accept exactly what that type's typed root accepts and are evaluated with the same pushdown planner.
- `GroupKeyInput` is `{ field: String!, mode: EACH | SET = EACH, bucket: DAY | WEEK | MONTH | QUARTER }`. `field` may be an indexed scalar or list field, an authored `@link` field, a `@neighbors` relation (grouped by neighbor note path), or the builtin `tags` (native note tags). `bucket` applies to date and datetime text and truncates to the bucket start (`WEEK` starts Monday, ISO). `EACH` counts a record once per value; `SET` keys a record by its sorted set of values. `also: [String!]` unions more fields into the key's values, and `classes: [{label, values, missing}]` then replaces the values with the labels of the classes holding them (a `missing` class also holds records with no values), dropping the rest: the outline passes the area tree as classes over a claim's concepts and tags, so an area's distinct members are one group however many concept and tag combinations exist. `firstClass: true` keeps only the earliest class a record takes (the outline lists areas deepest first, then by id, to count each claim in its display home), and `required: true` drops records with no value for the key from the groups and `total` (the product scope).
- The result is `{ total: Int!, groups: [{ values: [[String!]!]!, count: Int!, distinct: Int }]!, truncated: Boolean! }`; `distinct` counts the root's `distinct` key's values among each group's records (null without one). `values[i]` is the value list for `by[i]`: one element (or empty, for a missing value) in `EACH` mode, the sorted set in `SET` mode. `total` counts distinct matching records. Groups are sorted by count descending, then values. At most `first` groups (maximum 10,000) return; `truncated` says more existed.
- Unknown types, unknown or non-groupable fields, and `bucket` on a non-date field return GraphQL errors. A filter the planner cannot push down to the index returns an error, never a silently partial count.
- The read touches only index tables: no note projection, no file reads. At 50,000 assertions, grouping by `kind` and `confidence` answers in under 300 ms warm on the Mac mini, and grouping by a concept relation and `tags` in `SET` mode in under 1 s.
- Saved recipes and code mode return it unchanged, because they serialize the shared query result. `pkg/ontology/query/CONTEXT.md` and the public GraphQL contract document it.

### US2 - Region Area notes in the kb starter

- id:: ^SPEC-0145-US2
- summary:: A KB maintainer describes about 5 to 6 regions as Area notes that link concepts and name domain tags, and Rhizome validates them.
- status:: satisfied

#### Acceptance Criteria

- The kb ontology declares `Area` on `areas/**/*.md` with the fields in Key entities. `parent` uses `@display(role: PARENT)`, so the existing hierarchy validation reports cycles and the Trace view shows the tree.
- `Area` exposes `findings` as a section whose links to assertions are readable as `citedAssertions`. Those links are excluded from every membership input, so findings never feed membership.
- Concept, MapOfContent, Matter and FeatureArea are unchanged.
- `rzm init --restore kb` installs the ontology, scripts, task and views into an existing KB, and a KB without any Area notes keeps working: the new views show an empty state that explains how to add the first areas.
- The kb skill documents Area notes, what agents may change (structure through `areas.mjs evolve`, summary and findings text through `areas.mjs apply`) and what needs a person (`pin`, and the `audience` of an existing area).

### US3 - Live stats beside a stale summary

- id:: ^SPEC-0145-US3
- summary:: Every area shows live counts, recent activity and a "since this summary" delta computed on read, so numbers never wait for a maintenance run.
- status:: satisfied

#### Acceptance Criteria

- The outline computes, per area and from grouped counts: member total (distinct), counts by `kind` and `confidence`, open risks (kind `risk` whose `status` the shared `isOpen` rule in `lib/kinds.ts` keeps open) and decisions (by `kind`), claims per display home, claims per month, related areas (shared members), and unfiled claims (members of no area).
- "Since this summary" per area: new member claims created after `summarizedAt`, cited assertions edited after `summarizedAt` (by `updatedAt`) or superseded or withdrawn since, and sources newly contributing member claims.
- A view always pairs an area's summary with these facts and a badge such as "Summarized Dec 6, 214 newer claims". An area with no summary shows the facts and "Not summarized yet".
- An area whose distinct members exceed 1,500, or whose direct concepts exceed 12, shows a computed "too big" flag. Views never split it.
- The same logic runs as a code-mode read (`areas` in `module/scripts/reads/`) for agents, from one shared pure module, so views and scripts agree.

### US4 - Findings stay supported

- id:: ^SPEC-0145-US4
- summary:: A script verifies that every finding cites current, non-superseded, audience-appropriate member claims, and views show findings that fail.
- status:: satisfied

#### Acceptance Criteria

- `node .rhizome/modules/kb/scripts/areas.mjs verify` (and action `kb/areas-verify`) reports, per finding: citations that do not resolve, are not members of the area or a descendant, are withdrawn or superseded, were edited after `summarizedAt` (same id, newer `updatedAt`), or are restricted for the area's audience. It exits non-zero when any finding fails.
- Restricted means `sensitivity` is `team-only`, `leadership`, `internal`, `confidential`, `restricted` or `private`, in any case: the same labels every client read leaves out. For an area whose `audience` is `client` (the default), restricted claims are left out of the packet an agent summarizes from and may not be cited. When a client area links to a claim that has since become restricted, anywhere in the note, it is rewritten from current claims, and its old summary is withheld from its parent's packet. The index follows only wikilinks out of an area's text, so a client area's summary or findings that link to a note any other way are refused by `apply`, failed by `verify`, and withheld and rewritten in the same way. Live counts in views include them and say how many are restricted.
- Views mark a failing finding in place ("cites an edited claim") instead of hiding it.

### US5 - Weekly maintenance that never rereads the KB

- id:: ^SPEC-0145-US5
- summary:: A weekly scheduled task scores every area with a model-free check, and its prompt refreshes only the top few areas from bounded packets.
- status:: satisfied

#### Acceptance Criteria

- The starter ships `module/tasks/areas.yml` (`every: 7d`, `scope: team`). Its `check` runs `areas.mjs check`, which reads only the index and reports nothing to do when no area is due (its score, leaving out overlap, is under the threshold) and no established topic lacks an area. A topic is a Concept or `domain/*` tag, and it is established at 3 claims. A KB with no Areas needs work once it has two established topics. Crowded or overlapping areas alone never start a run, so a structure an agent chose to keep does not cost a run every week.
- An area with no current claim its audience can see is never due, because no refresh could cite anything. The check and `structure` list it for a structure decision.
- `products` on an Area is a label a person sets. It never narrows membership or the packet: `audience` controls disclosure, and topics control membership.
- The score per area combines: citation rot (any failing finding is a hard trigger), churn since `summarizedAt` relative to size, `patches` since `rewrittenAt`, unfiled pressure, sibling overlap, and missing summaries, weighted by visibility (top-level areas weigh more). The check prints the ranked list with each signal.
- `areas.mjs packet --top <K>` (default 5, configurable in the task) emits one bounded packet per selected area: the live stats, the current text, failing findings, up to 30 member claims (headline, prose excerpt, kind, confidence, `validFrom`, id; new or changed claims first for a patch, a sample across concepts, domains and kinds for a rewrite; never superseded or withdrawn), and for parents the child summaries. Each packet stays under about 4,000 tokens. Semantic misfit (share of `semantic:` hits for the summary that are members) is added when semantic search is available, and skipped otherwise.
- Text refreshes run bottom-up: leaves before parents, parents from child summaries. After 4 patches, or for one rotating quiet area per run, an area is rewritten from primary evidence and `rewrittenAt` is set.
- `areas.mjs structure` prints one bounded packet for judging structure: the tree, the Concepts and domain tags in no area with their claim counts, unfiled totals, and crowded or overlapping areas. It works on a KB with no Areas.
- `areas.mjs evolve` applies one batch that creates, updates or merges areas. It checks the resulting hierarchy before writing anything and refuses cycles, unknown Concepts, a new area outside the top of `areas/` or sharing its file name with another note, a new area while `notes.includes` leaves out `areas/`, product leaks, source-owned notes, changes to `pin`, `products` or an existing `audience`, merging away an area that is pinned, named in another Markdown, HTML, YAML or canvas file or holds anything beyond the shape `evolve` and `apply` write, a client area over only restricted claims, a parent and child in different products, a batch that empties an area, and any batch that leaves a placed topic without an area. Reapplying a batch writes nothing. Ids stay stable across retitling and re-parenting.
- `evolve` marks each summarized area whose membership inputs changed as due for a rewrite and returns the areas to refresh, leaves first, so an interrupted run resumes from the next check. It compares each note with the bytes it planned from immediately before changing it, and stops rather than overwrite or delete a newer edit. Running the same batch again finishes it.
- Every ingest and standalone curation, and the weekly task, evolve the structure before refreshing text, without asking for approval, then report the areas created, changed or merged and the topics left unplaced. The first ingest into a KB with no Areas creates them when the evidence supports at least two topics. Preview and read-only requests change nothing.
- `areas.mjs apply` writes an agent's new summary and findings to the note, sets `summarizedAt` and `patches`, and refuses text whose findings fail `verify`.
- `kb-graph.mjs apply` reports which areas each applied batch touched, as a starting point for ingest. The coordinator also accounts for old and new assertion membership and parent areas.
- A request to ingest includes parallel read-only extraction for substantial transcripts where available, one coordinator for writes, evidence-based curation, and immediate verification of affected Neighborhoods and Areas, leaves first. Weekly ranking never limits this pass. Report blocked refreshes as incomplete and skip unchanged writes on replay.
- Weekly maintenance compares sources across ingestions, revisits accumulated patches and improves the Area structure across the whole KB.
- The KB skill and its four shortcuts share the same workflows for ingest, curation, read-only next steps and grounded briefs.

### US6 - Atlas

- id:: ^SPEC-0145-US6
- summary:: A person sees the KB as a map: areas are regions, concepts are cities, confidence is terrain, and the map stays recognizable as the KB grows.
- status:: satisfied

#### Acceptance Criteria

- Regions come from top-level Area notes and sub-regions from child areas. Cities come from each area's concepts, sized by live member counts. Nothing in the layout is a hand-written list.
- Positions are deterministic from stable ids (and top-level `pin` when set), so adding claims or concepts does not move existing regions.
- When the KB holds no more claims than the claim cap (5,000 by default), every claim is drawn as its own mark: on its home city's rings in the sector of its kind, or in its area's countryside. One partition of what stands in each city drives its plan, street names and quarters. Below Region zoom the countryside's claims are quiet stipple, risks excepted.
- A KB too large for the sheet at full scale is drawn at a smaller scale: city walls, the gaps between them and each claim's ground shrink together until no two walls overlap, and the City and Street altitudes and the deepest zoom move deeper to match. A KB that fits (the 1,241-claim SalesBridge KB does) keeps full scale.
- Past the cap the marks are a sample taken from grouped counts: one mark for about every N claims, where N is the smallest of 2, 5, 10, 20, 50 and so on that keeps the map to about 2,500 marks. Sampled marks carry their place's kinds, footings and share of open risks, and are placed and drawn like claims. The cartouche and the key say how many claims a mark stands for. A selected area or city, and the widest area or city the camera comes to rest in, loads and draws its own claims in place of its sample when it fits under the cap.
- Names follow size on screen, not fixed zoom levels. A region is named until it outgrows the frame. A sub-region is named once its parent fills most of the frame. Each region's two largest cities are named from anywhere, a sub-region's largest once its region fills most of the frame, and the rest once their own area does or their wall is wide enough to carry a name. A phone at the whole-atlas view names each region and its largest city.
- Terrain comes from the confidence mix: soft ground under hypotheses and marsh under guesses, drawn as patches where those claims stand (countryside claims cluster by footing), and fog over open questions. Sampled, the patches stand under the sampled marks. The key and the field guide's ground bar use the same names: solid, soft, marsh, fog, uncharted.
- An area's or concept's headline figure is its member claims. A figure that counts only what is drawn in a place says so, and a list whose rows add up to more than the whole says why. With claims loaded, open risks and questions use the shared open-or-closed rule.
- Selecting a region shows its summary, live stats, badge and findings. Selecting a city shows its member counts, its decisions, open questions and risks by name when claims are loaded, a zoom to walk its streets, and a paged claim list on demand. Selecting a claim shows its text, footing, the date it holds from (`validFrom`, else its source's date) and when it was filed.
- The altitude scale names the selection's level while the camera rests on it. On a wide screen the field guide opens with a selection and a compact key sits by the minimap; on a phone the guide is a bottom sheet that lowers to its title row.
- A time lens fades content outside the chosen window, defaulting to all time. With claims loaded, each claim is dated by its source's date, else by when it was filed.

### US7 - Boards

- id:: ^SPEC-0145-US7
- summary:: A person zooms from the top board of areas into an area board whose items render in typed lenses, and from there into concepts and claims.
- status:: satisfied

#### Acceptance Criteria

- The top board shows one card per top-level area with its summary, live stats and badge. Opening an area shows its child areas and concepts as cards, plus typed lenses for its members: a risk matrix (count and top 3 per cell), a decision timeline binned by week or month over the data's own range, and a kind breakdown.
- A board scrolls like a page (2026-12-23). The fit fills the frame's width, and the frame's width alone sets the columns. A board no wider than its frame stays centred, and a resize relays its columns and keeps the zoom relative to the fit. A board zoomed wider than its frame scrolls sideways, and a resize changes neither its columns nor its scale.
- No board lists more than one screen of cards. Past that, cards group by a computed key (child area, concept, month) and open as sub-boards.
- Claim cards appear only at concept level and page with `offset`.

### US8 - Strata

- id:: ^SPEC-0145-US8
- summary:: A person sees how understanding formed over time: a river of themes with source pins, a hover card, and click to zoom.
- status:: satisfied

#### Acceptance Criteria

- Bands are the top 8 areas by members (the rest fold into "Other"), sized by member claims. A claim sits on its source's recorded date (or the date that starts the source's file name), since a KB is often ingested weeks after the meetings it records; only claims without a dated source fall back to their creation week or month from grouped counts. Pins are sources by that date: shape shows the source kind, size the claims it contributed.
- Hovering a pin shows the date, title, headline, claims by area, and decisions and risks it contributed. Clicking zooms to that period; Esc or "Back out" returns.
- Pins bin by week, month or quarter until they fit; ticks are monthly or quarterly.

### US9 - Structure

- id:: ^SPEC-0145-US9
- summary:: A person sees the KB's structure as a circle pack: areas contain child areas and concepts, and every claim is one dot at its home, coloured by its health.
- status:: satisfied

#### Acceptance Criteria

- Up to the dot cap, each claim is drawn once, as a dot at its home: the concept of its that is drawn deepest (among those, the smallest), or with no concept the "Other claims" of the deepest area whose domain tags it carries. Claims in no area sit in "Unfiled". A circle's size follows the dots inside it.
- Counting rule: a circle's figure on the canvas, the ribbon and the health legend count the claims drawn inside it, and say so. An area's or concept's headline figure in the panel is its member claims, shown beside the drawn count, and the claims it has drawn elsewhere ("265 drawn here · 397 member claims · 132 drawn elsewhere"). No two unlabelled figures describe the same circle.
- A dot's health is open risk, contested, hypothesis, validated, or guess or unrated. A risk or question closed by its status (the shared open/closed rule) takes its confidence's health instead.
- Past the cap the same picture comes from grouped counts, with the same homes and the same figures. A dot is a batch of claims of one health: a full dot stands for a round number of claims, chosen so a scope draws about 2,500 dots at most, a smaller dot stands for the remainder, and the key gives the number. From the whole KB, an area too small to show the circles inside it holds all its claims as its own dots. Inside a top-level area, that area is drawn in full at a finer unit of its own, and an area or concept at or under the cap draws its claims one dot each.
- Clicking zooms into a circle; the side panel shows the same summary, stats and badge as Atlas. Zooming in turns dots into whole labels, headlines and, for a focused claim, its full text with its source and contradicting claims. Header text comes from the data.

### US11 - Room to be immersive

- id:: ^SPEC-0145-US11
- summary:: A person can give a rich view the whole window, and every vault view uses the space it gets, on a desktop or a phone.
- status:: ready

#### Acceptance Criteria

- Every custom view has a "Full window" control that hides Rhizome's sidebar, top bar and pane chrome so the view fills the window; Esc or the same control returns, and the state survives a reload of the view's URL.
- Atlas, Boards, Strata and Structure fill the width and height of the space they get and grow when it grows; none draws at a fixed pixel size with empty space below.
- The four views are tabs of Explore's header, with the product menu and each view's own controls on one line above a canvas that reaches the page's edges (2026-12-21).
- At phone width (390 px) each view stays usable: its side panel becomes a drawer or bottom sheet, and touch can pan, zoom and select.
- A responsive replacement for Rhizome's left sidebar on phones is out of scope (Drew, 2026-12-06).

### US10 - Proven at 50,000 claims

- id:: ^SPEC-0145-US10
- summary:: The layer and views are measured on the real SalesBridge KB and on a generated 50,000-claim copy, and stay usable on both.
- status:: ready

#### Acceptance Criteria

- A generator outside the repository builds a 50,000-claim copy of the KB as notes, from the same growth model as the comps' `make_scaled.py`. Client data never enters the repository.
- Measured on that copy in the running app on the Mac mini: each view's outline read completes in under 2 s cold and the view renders without a capped notice; `areas.mjs check` completes in under 5 s.
- The effort records the measurements and screenshots of all four views on the real KB and on the copy.

## Requirements

- Each view MUST be as rich as its comp where the data allows: it draws individual claims when its scope holds at most 5,000 (`useClaimDots`) and grouped counts past that, draws the relations it has (areas sharing members, concepts sharing claims), and shows the editorial layer area notes carry (summaries, findings, concepts with no claims yet) (Drew, 2026-12-06).

- MUST keep views within the view import rules: `react`, `@tanstack/react-query`, `lucide-react`, `@rhizome/ui` and `@rhizome/kit` only. Layouts (circle packing, map regions, river stacking) are ported into the view folder.
- MUST NOT commit derived data: no cached counts, fingerprints or positions in notes or generated files. `summarizedAt`, `rewrittenAt` and `patches` are the only bookkeeping an agent writes.
- MUST compute area membership from typed links and tags only. Findings links never count.
- MUST keep all four views on one shared outline module and one shared membership module also used by the code-mode read.
- MUST follow `SCALE.md` rules: aggregate before drawing, structure from data, outline up front and detail on demand, stable positions.
- SHOULD keep each grouped-count call under 300 ms warm at 50,000 claims, and the whole outline under 2 s cold.
- MAY honor `pin` on top-level areas only.
- MUST NOT assume one product. The outline read takes an optional product scope and passes it to every typed and `groupCounts` read (records with no `products` are shared and stay in every scope, per the starter's existing rule); a grouped count keys by a required `products` class holding the product and the shared records, so out-of-scope records add no groups and a group's distinct sources count each source once. Area notes MAY carry `products`. Views show the current scope and a product switcher when the KB has more than one product. Per-product continents in Atlas, and cross-product connective areas, are a later refinement that this shape must allow without a data change.

## Decisions

- Membership is many-to-many with no primary area (council round 1, all four members).
- Notes hold judgment only; everything derived is computed on read (council round 1).
- The grouped-count read lands in this effort, because the KB views' single `first: 5000` read caps around month 6 at SalesBridge's rate, and paging does not make counting cheap (council round 1, revised decision).
- Refresh budget: weekly, top 5 by default, bounded packets (council round 1).
- Region level: about 5 to 6 Area notes, each linking concepts and naming `domain/*` tags (council round 1).
- Agents own Area structure and evolve it as part of ingest, replacing council round 1's rule that structure changes need a person (Drew, 2026-12-23). `pin` and an existing area's `audience` stay with a person, because one is a layout choice and the other controls disclosure.
- Views in scope: Atlas, Boards, Strata, Structure. Orbits and Tours are out (Drew, 2026-12-06).

## Open questions

- None that block the slice. Later: migrate the existing KB views to `groupCounts`; decide whether a second starter (matters) justifies a shared Area interface.

## Documentation plan

- Engine: `pkg/ontology/query/CONTEXT.md` and the GraphQL contract spec gain `groupCounts`.
- Starter: the kb skill gains an Areas reference (authoring, what agents may change, the maintenance task, verify).
- `docs/design/vault-views/README.md` points to this spec.
