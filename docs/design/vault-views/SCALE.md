# Designing the vault views for scale

The SalesBridge KB covers 6 weeks: 57 sources, 1,241 claims. Real engagements run 12 to 24 months. Design every view for that size now, and tune performance only when it actually hurts.

## Target size

| | Today | Design target |
|---|---|---|
| Sources (meetings, briefs, references) | 57 | 2,000 |
| Claims | 1,241 | 50,000 |
| Concepts | 25 | 200+ |
| Decisions | 41 | 1,500 |
| Time span | 6 weeks | 18 to 24 months |

Test data: add `?scale=10` (12k claims, 12 months) or `?scale=40` (50k claims, 18 months) to any comp URL. `data/make_scaled.py` builds these by replaying the real KB across workstreams and time. They are synthetic: workstream copies share base names, so repeated labels are partly an artifact, but the counts are realistic.

## What the 40x test showed (2026-12-06)

Loading is fine: every comp loaded 50k claims in 0.4 to 3 seconds. The problems are visual. Things that were drawn one per item turn into clutter.

- **Atlas (02):** holds its shape, but the hand-written concept-to-region list doesn't cover new concepts, so they all fall into "The System". Repeated city labels pile up, and the Risks island becomes 144 crammed hazard marks.
- **Boards (01):** the hand-arranged top board survives. The generated boards ("What's risky", "What's decided") become unreadable columns with no grouping.
- **Typed lenses (05):** the diagrams overflow. The risk matrix cells stack dozens of marks, the decision timeline axis is fixed to Oct 22 to Dec 4, the system plate runs off the card, and the options tree lists duplicates.
- **Circle pack (06):** scales best, because containment aggregates by nature. Its header text is hard-coded to the small KB.
- **Orbits (07):** already caps each view at about 44 bodies and folds the rest into "N more".

## Rules for every view

1. **Aggregate before drawing.** Every level shows at most about 50 to 100 marks. Past that, group by region, kind or time bin and show a count. Groups split as you zoom in. Nothing is drawn one per claim above street level.
2. **Structure comes from the data, not hand lists.** Regions, topics and groupings are proposed by a script, using links, tags, folders, ontology types and workstreams. Agents name them and fix the edge cases. New items get placed by the same rules automatically.
3. **Rollups are precomputed.** A script computes counts, health, settled versus open, recency and per-time-bin totals for every group, at index time. Views read the rollups and never scan all claims on hover or on every frame.
4. **Outline up front, detail on demand.** Load titles, kinds, weights, health and positions for everything. Fetch full text, quotes and transcripts when an item gets big enough on screen or is clicked.
5. **Positions are stable.** Save layout positions. Place new items near what they link to, so the map you learned last month still holds.
6. **Default to "now".** Long projects need a recent window by default (last 30 to 90 days, or open items only), with history one step away, for example a time scrubber.
7. **Agent text is incremental.** Agent-written summaries are refreshed only for groups whose content changed since the last run.

## Per view

- **Atlas:** regions come from clustering, with workstreams as sub-regions. Past the claim cap the world is drawn at a smaller scale with a deeper zoom, the marks are a sample (one for every so many claims), and the place in view loads its own claims. Names appear by size on screen: regions, then sub-regions, then cities. Labels are deduplicated by preferring the largest instance. Add a time lens that fades content outside the chosen window.
- **Boards:** a board never lists more than one screen of cards. Group by a computed key (theme, workstream, month), show group cards with rollups, and let the groups open as sub-boards. Hand arrangement applies to the top board or two; generated boards use layout templates.
- **Typed lenses inside boards:** each lens names its own aggregation. Risk matrix cells show a count and the top 3. Timelines bin by week or month and get their range from the data. Architecture groups components by layer and workstream.
- **Strata:** markers bin by week or month at the top level. Show the top N themes and fold the rest into "Other". Ticks are monthly or quarterly. Being reworked now with these rules.
- **Circle pack:** already fine. It needs live counts and an evidence cap per item, which it has.
- **Orbits:** keep the per-view cap. Rank by urgency so "N more" holds the least urgent items.
