# Strawman: a maintained abstraction layer for Rhizome vaults

Status: strawman for council review, 2026-12-06. Not a spec yet. The spec follows the council.

## Goal

Drew wants humans to look across a whole vault or KB at different levels of abstraction: see the big picture, then zoom into the areas that matter, in a human-friendly form, without wading through every linked note and YAML entry. Projects run 12 to 24 months (about 2,000 sources and 50,000 claims; see `SCALE.md`). His framing: "KB maintenance/ingestion might need to maintain some levels of abstraction, e.g. the graph has progressive disclosure built in through nodes that are created/maintained by agents and expand in depth as the KB grows."

Constraint from Drew: agents may maintain these as content is ingested, but upkeep must not need large runs or many tokens each time. Scripts and algorithms (code-mode scripts, module actions) should do most of the work, with agents adjusting names, summaries and layout. Approaches that should scale are fine; tune performance when it actually hurts.

## Views this must power

The comps in this folder (`index.html` switches between them) settled on these views (see `BRIEF.md` and the memory of Drew's feedback):

- Primary, semantic: **Atlas** (02-cartography: regions, cities, streets, terrain for confidence), **Boards** (01 nested boards merged with 05 typed lenses: zoom from an atlas city into a board whose items render in typed forms), **Orbits** (07: re-centering triage view, mainly for matters-style vaults). **Tours** (10) as a feature: an authored list of camera stops plus captions.
- Secondary, about the KB itself: **Strata** (09: how understanding formed over time) and **Circle pack** (06: the KB's structure).

Run any comp with `?scale=10` or `?scale=40` for synthetic long-project data. At 40x, loading was fine (0.4 to 3 s for 50k claims) but anything drawn one-per-item became clutter, and hand-written groupings (atlas regions) failed to absorb new content.

## What Rhizome already has (grounding, verified in the repo)

- Ontology: notes become types through `@node`/`@source`; interfaces via `implements`; relations via `@link`, `@neighbors`, `@reverse`, `@contains`. A hierarchy primitive exists: `@display(role: PARENT)` on a single-valued self `@link`, with cycle validation and subtree rollups in the Trace view (`docs/specs/technical/group-views-and-view-platform.md` §Hierarchy). The agentic-engineering starter's `FeatureArea.parent` uses it.
- Saved query recipes (`saved-query-recipes.md`), module actions (`module-actions.md`), code mode (`rzm agent code execute`, `persistent-agent-code-mode.md`), scheduled tasks with a model-free pre-flight `check` and a `prompt` run in the person's harness (`scheduled-tasks.md`; example `starters/compounding/module/tasks/mine.yml`).
- Views and experiences (`experiences.md`, `custom-view-apps.md`, `unified-view-contract.md`); `scope-overview.md` proposes an aggregate `GET /api/v1/ontology/shape` endpoint and records why the all-notes force graph was removed (2,515 notes became ~2,900 nodes and 17,500 edges, unreadable, 1.5 s freeze). The Sigma graph stack still lives in Explorer.
- Derived work (`pkg/store/derived_work.go`) is an internal ticket queue for embeddings and graph scores; modules cannot register kinds. Post-ingest extension points today: the module lifecycle `index:` action, starter hooks, scheduled tasks.
- KB starter (`pkg/app/cli/init/templates/starters/kb/`): ontology types `Assertion`, `Source`, `Concept` (with `linkedAssertions`/`linkingAssertions`), `Artifact`, `MapOfContent` (matches `_moc.md`, `MOCs/**/*.md`), YAML model records (`KbItem`, `KbClaim`, `KbRule`, ...). Ingest is map/reduce through `kb-graph.mjs apply --batch` with deterministic ids. Code-mode reads (`orient`, `inventory`, `thin-ice`, ...). Views include a TopicMap sized by member count. Concept "Current state" blocks and MOCs in the SalesBridge KB are written by AO's external toolchain (`render_concept_state.js`, `moc_digest.py`), not by Rhizome; Rhizome has no dirty-refresh mechanism for them.
- Matters (Drew's vault): agent-maintained radar items (3 to 5 outcomes per matter) as `#radar` list items with `updated::`; staleness ("Meetings since the radar", "Nothing moved in 14 days") is computed on read in `.rhizome/views/matters/model.ts:340-385`, never stored.

## Proposal

### 1. Abstraction nodes are notes

A new interface, provisionally `Area`, implemented by notes (for example `areas/<slug>.md`, or by existing types such as KB `Concept`/`MapOfContent`, matters `Matter`, agentic-engineering `FeatureArea`). An area has:

- stable id and title
- `parent` (the existing PARENT hierarchy role; a single primary tree)
- a **membership rule**: a declarative query over types, tags, links, concepts, workstreams or folders, plus explicit include/exclude lists for exceptions
- an agent-written **summary** (2 to 4 sentences) and 3 to 5 **findings**, each citing member records (the radar-item pattern, generalized)
- `summarized-at` and a **member fingerprint** recorded when the summary was written
- optional layout hints (seed position, pinned)

Because areas are notes they are versioned, reviewable, linkable, and usable by agents for retrieval (start from the top summaries instead of searching 50k claims).

### 2. Membership is computed by script

A deterministic script evaluates membership rules at index time. Each record gets exactly one **primary** area (the stable map) and any number of **secondary** groupings (lenses: workstream, time, risk). Records no rule catches go to an "unfiled" queue for an agent.

### 3. Rollups are computed, never authored

Counts by kind, health (validated / hypothesis / guess, open risks, rule violations), settled vs. open, recency, and per-period totals per area, computed by script (code mode or a module action) and cached; views read them and never scan all records interactively. Computed staleness flags (the matters pattern): "N new members since summary", "nothing moved in 14 days", "unfiled items".

### 4. The tree grows by split and merge

When an area's direct members pass a threshold (around 50), a script proposes a split by clustering its members (links, shared concepts, tags, embeddings); an agent names the children and writes their rules and summaries; a human or the agent accepts. Tiny areas are proposed for merge. A split keeps the parent's identity and position; children occupy the parent's territory. Depth therefore grows where content piles up and stays shallow elsewhere.

### 5. Summaries refresh only when dirty

Ingest updates membership (no model). An area whose fingerprint changed beyond a threshold is dirty. A scheduled task's model-free `check` counts dirty areas; its `prompt` refreshes only those, each with a bounded input (rollups plus the top-K members by weight and what changed). Cost scales with what changed, not vault size. Views show `summarized-at` and fall back to computed rollups when a summary is stale or missing.

### 6. Layout is persisted

Positions for areas and top-level items are stored and reused so maps stay recognizable. New items are placed near what they link to; sibling areas are placed by link affinity so map distance carries some meaning.

### 7. Views read an outline, then fetch detail

An outline (area tree, rollups, item headlines and kinds, positions) loads up front; full text, quotes and transcripts are fetched when an item grows large on screen or is clicked.

## Open questions for the council

1. Should areas be authored notes (as proposed) or a derived artifact (index tables plus a sidecar for agent text)? What breaks either way?
2. One primary tree plus secondary groupings, or a DAG? Is "exactly one primary area per record" right for KB claims that touch several concepts?
3. Should this be a Rhizome platform capability (interface, membership engine, rollup endpoint, dirty tracking) or a starter/module pattern (scripts in the KB starter, matters and others each implementing it)? Where is the line?
4. How should it relate to existing structures: KB `Concept` and `MapOfContent`, matters `Matter` and radar items, agentic-engineering `FeatureArea`? Generalize them into `Area`, or layer areas above them?
5. Split/merge: thresholds, who decides, how to prevent churn and keep maps stable, and how the clustering proposal works without heavy compute.
6. Summary trust: citations, validation that findings are supported by members, staleness display, and what an agent may change without a human.
7. Where rollups and layout positions live (notes, generated files, index tables, `.rhizome/state`), given git-diff noise and multi-user repos.
8. Cost model: what runs on every ingest vs. on a schedule vs. on request, and a rough token budget for a 50k-claim KB.
9. The smallest first slice that proves the idea end to end (which vault, which view, which parts stubbed).
10. Anything in this framing that is wrong, missing, or over-built.
