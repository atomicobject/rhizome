---
type: EffortNote
id: "EFF-2026-12-13-11-49"
aliases: ["EFF-2026-12-13-11-49"]
name: "Read and explore the knowledge base from Home"
created-at: "2026-12-13T16:49:43Z"
status: complete
summary: "Open the KB on its area directory, carry selections across visual views and keep decision work in an adjacent tab."
governing-specs: ["[[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]]","[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]","[[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]"]
closed-at: "2026-12-13T17:05:04Z"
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

Home and Knowledge use one area directory. Readers can search topic names, aliases and headlines, expand linked examples by kind, and open the selected area in Boards or Atlas. Decision check keeps the previous group page ID and scoped search. Explore replaces the Experimental folder and carries the product and area or topic across four modes. The original standalone URLs still resolve.

Boards adopts the workspace surfaces and denser overview. Atlas keeps its cartography with updated controls. The reader uses an area index without a miniature because a faithful miniature would exceed the Home read budget.

## Execution Notes

- 2026-12-13T16:49:43Z. The investigation found that Atlas uses pins, claim weights and city bounds to place its regions. The directory lacks those inputs. Use the agreed fallback of a text index with direct area links to both canvases.
- 2026-12-13T16:52:00Z. The focused visual and navigation tests passed. Strata uses its top-level band for a selected topic or subarea while retaining the original path for the next mode.
- 2026-12-13T16:58:00Z. Browser tests confirmed the host remembers a chosen group tab across browser contexts. The decision test now returns to Home before the next scenario. Replaced its outdated Needs you expectations with the current expandable Project risks controls.
- 2026-12-13T17:02:06Z. Verified both area links, search, examples, all four modes, reload, Decision check and sidebar order on an isolated copy at 1360 × 850 and 920 × 850, each light and dark at 1.5×. The page and panel made five GraphQL requests on Home. Switching areas, opening examples and searching added none. A separate click-through carried a product and a topic through all four modes and changed the selected area in Strata.
- 2026-12-13T17:03:08Z. Five fresh cache keys on an indexed copy with embeddings disabled gave a 94 ms median orientation read (93 to 97 ms). Each returned 1,294 assertions. This checks R5 on this copy only. The existing orientation limit is unchanged.

## Verification

- `node --test pkg/app/cli/init/testdata/kb/*.test.mjs` passed all 438 tests. `go test ./pkg/app/cli/init/...` passed.
- `cd web && npm run test:e2e:kb` passed all five tests against the built web assets on port 47932. The test vault uses invented records.
- `make build`, a disposable `rzm init --workflow none --addons kb --agents claude --search off --binary-manager external` and `rzm init --check` passed. Installed views matched the starter. `rzm validate views` found no issues among 29 views in the trial copy.
- `make check` passed during development. The focused suites above cover the completed UI. A separate strict TypeScript comparison of the starter entries reported the same eight diagnostics as the branch base.
- `./scripts/rzm validate frozen-scope-drift` passed. `./scripts/rzm validate` reported one pre-existing invalid summary on line 7 of the December 4 native modeling effort, unchanged from `ee08bd096`. It reported no broken links or ID collisions.

## Review Ledger

Reviewed the local diff and private captures. Branch integration, independent review and publication belong to the parent change.

## Deviations

The implementation brief allowed dropping the miniature. No other scope changes.

## Closure Checklist

- [ ] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

Carried forward on 2026-12-13: The implementation brief requests branch closure after the focused KB checks. The integration lead owns independent review and full CI on the combined change before merge.

## Follow-ups

- Strata: a Space-pinned band selection lives in local state and is lost on Back/Forward.

## Compounding Follow-ups

The KB browser suite now exercises the group default and returns to it after testing Decision check. No remaining follow-ups for this slice.

## Status

Complete on the implementation branch. No live vault changed. The selected stories describe wider behavior and keep their existing status.
