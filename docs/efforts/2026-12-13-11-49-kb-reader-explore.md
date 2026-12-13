---
type: EffortNote
id: "EFF-2026-12-13-11-49"
aliases: ["EFF-2026-12-13-11-49"]
name: "Read and explore the knowledge base from Home"
created-at: "2026-12-13T16:49:43Z"
status: planned
summary: "Open the KB on its area directory, carry selections across visual views and keep decision work in an adjacent tab."
governing-specs: ["[[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]]","[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]","[[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]"]
---

# Read and explore the knowledge base from Home

## Scope

The standalone KB opens on its subjects. This slice covers navigation and presentation in the KB starter only. Preserve the detailed Knowledge directory, existing decision search and the four standalone routes. No host, ontology, data, publication or legacy AO KB changes.

## Spec Set (Frozen)

- [[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]] (last updated 2026-12-01)
- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-13)
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]] (last updated 2026-12-06)

## Stories In Scope (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US6|SPEC-0144-US6]]: Find a decision from Home or the topic directory, compare it with the position it replaced and trace the cited passages.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US6|SPEC-0145-US6]]: A person sees the KB as a map: areas are regions, concepts are cities, confidence is terrain, and the map stays recognizable as the KB grows.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US7|SPEC-0145-US7]]: A person zooms from the top board of areas into an area board whose items render in typed lenses, and from there into concepts and claims.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US8|SPEC-0145-US8]]: A person sees how understanding formed over time: a river of themes with source pins, a hover card, and click to zoom.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US9|SPEC-0145-US9]]: A person sees the KB's structure as a circle pack: areas contain child areas and concepts, and every claim is one dot at its home, coloured by its health.

## Spec Coverage Checklist

- SPEC-0135 R5 and SPEC-0144 US6. Reuse the topic directory on Home and preserve decision search on the adjacent tab. Check the browser reads, record links and the decision route.
- SPEC-0145 US6 through US9. Put the four visual views in Explore. Check place and product transfer, the new Boards treatment, the Atlas controls and the old URLs. The wider stories retain their existing status.

## Plan

1. Port the Boards surfaces and Atlas controls onto the current views. Check the KB node suite.
2. Replace the Experimental sidebar folder with Explore, using view parameters for mode, product and place. Exercise transitions and history.
3. Use the same area groups and filtered topics on Home and Knowledge. Keep the existing decision page under its stable ID. Verify examples and area links without outline, claim detail or model reads on Home.
4. Update the governing text and starter guide. Run init tests, KB browser tests and an isolated click-through at both target widths in light and dark. Keep all trial captures outside the repository.

## Original Intended Delivery

Give a reader a quick way to learn what the KB covers, read examples and enter a visual view at the same place. Keep decision work one tab away.

## Actual Delivered

Record verified delivery, including partial outcomes.

## Execution Notes

- 2026-12-13T16:49:43Z. The investigation found that Atlas uses pins, claim weights and city bounds to place its regions. The directory lacks those inputs. Use the agreed fallback of a text index with direct area links to both canvases.

## Deviations

None.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Record recurring friction and the smallest durable improvement.

## Status

In progress on the implementation branch.
