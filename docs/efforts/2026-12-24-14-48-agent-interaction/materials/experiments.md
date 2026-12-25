# What the interaction prototypes established

[Design recommendation](proposal.md) · Rhizome CLI v0.61.0 dev ce1111187 · 24 December 2026

The fixtures are synthetic. Search embeddings were off. The CLI ran locally in newly initialized vaults. These are tests of information, graph traversal, and serialization. There is no end-to-end speed claim. The trial does not establish prevalence in everyday work.

## A second correction can change the answer

[The replay](probe.mjs) installs the KB fixture from [the integration test](../../../../tests/integration/agent_code_progressive/skill_inquiry_test.go). A complete inbound read on F06 finds one superseded claim. A larger nested query finds a challenge, a correction, the replacement claim, the affected rule, and two pending checks. One named source, ghost, is unresolved.

[The additional read](follow.mjs) asks for incoming claims on the **replacement** while it fetches the original passages. Both promise branches start before either finishes. This demonstrates dependency order at the caller. It does not measure physical overlap at the store. The grouping key is predicate. The filter binds the known KB's authored object IDs. This is an internal, single-product, unambiguous fixture. The choice of predicate and correction semantics is explicit in this example.

| Observation | Original vault | Additional correction |
| --- | --- | --- |
| First two passages | “We received no alert.” and “The alert arrived late.” | Identical |
| Installed trace | Returns both passages | Flags the replacement as superseded and returns the same two passages |
| Incoming changes at the replacement | 0 | 1 supersession |
| Further passage retrieved | None needed on this branch | “The late alert went to Support. Finance never received it.” |

The installed reader already signals that another read is warranted. The proposed improvement makes the next read directly available. One further hop was deliberately enough here. A generic traversal must handle incomplete groups, cycles, authorization, ambiguous identifiers, and budgets. The example does not measure whether users benefit more from counts, a small direct expansion, or improved examples alone.

### An unexpected identity mismatch

The claims about F06 and F07 share a YAML host. A `subjects` equality filter on either canonical embedded ref returned the same four claims. Both lookups had complete typed-root coverage. The `subjectIds` filter on the domain ID and the record's inbound neighborhood each gave just its own claim. [Target resolution](../../../../pkg/ontology/pushdown/link_targets.go) uses note paths. A generated plan must distinguish note identity from embedded identity before suggesting such a join. Never treat a domain ID as globally unique without checking its scope.

### Can discovery stay current?

The [map experiment](lab.py) installs a schema with one type, then adds Dispatch, its approval link, and the reverse outgoing field on ShippingRelease. It reads live field kind and declared target, gets the actual query roots from selected fragments, and runs the generated examples. Both directions resolved the expected record. Removing only the reverse declaration removed that example. Every revision changed the schema hash. The program and skills stayed unchanged. The experiment covers bounded public link and reverse fields on two types. It does not establish automatic discovery of arbitrary scripts or new effect semantics.

## Token measurements

We counted exact UTF-8 strings with tiktoken 0.12.0 using o200k_base and cl100k_base. The first number in each pair is o200k_base. These are proxies for comparing formats, independent of the model serving a request. They exclude system instructions, tool framing, reasoning, cache effects, and retries. Repeated deterministic runs agreed. The receipt of any structured page stays with the rows.

| Same result | Compact objects | JSON columns and rows | Escaped tabs with header |
| --- | ---: | ---: | ---: |
| One wide record | 105 / 103 | 108 / 106 | 108 / 108 |
| Six of 24, capped | 171 / 170 | 144 / 143 | 136 / 135 |
| 24 rows, three fields | 585 / 587 | 450 / 452 | 387 / 391 |
| 24 rows, nine fields | 1,542 / 1,544 | 924 / 903 | 864 / 869 |
| Six nested graph records | 523 / 515 | 482 / 479 | 497 / 499 |

The table saves 44% on the wide result because repeated field names dominate. Its framing costs more on one record. Nested values keep most of their keys. All variants decode to identical values, field order, and coverage. Separate checks cover tabs, quotes, newlines, arrays, nulls, JSON-looking strings, and error metadata. The experimental switch required a 20% saving on both tokenizers. In production I would also require homogeneous flat rows, preserve headings on each page, and keep a labeled rendering available. Preserve JSON at the program boundary. The host can pick a model-facing rendering without changing the API.

### Query syntax

These are exact-match queries, all lowered to the same GraphQL and executed. The three spellings returned identical ordered data and coverage. The shorthand only supports an indexed conjunction with a fixed limit and scalar projection.

| Query body | GraphQL | JSON object | Short line |
| --- | ---: | ---: | ---: |
| One identifier | 27 / 26 | 26 / 25 | 15 / 15 |
| Two predicates and nine fields | 48 / 48 | 42 / 42 | 31 / 32 |
| Change the group | 49 / 49 | 43 / 43 | 32 / 33 |
| Additional explanation assumed | 0 | 35 / 34 | 45 / 44 |

The control assumes the agent knows GraphQL. The short line saves 46 tokens across these three standalone o200k_base requests. Its experimental instructions cost 45, leaving one token. A prepared GraphQL document was 51 tokens and changing its group took seven in variables. Editing the equivalent object took ten. Neither comparison includes platform-specific wrappers. A fluent client may still help if it prevents errors. Its case rests on a behavior trial.

### Files and the graph

| Task | Observed output, o200k_base | Interpretation |
| --- | --- | --- |
| Read a short known source note | 19 for text, 83 for the query payload with path and coverage | The raw text suffices when the caller already knows the path and wants the whole note. |
| Select eight active Kite records | 1,652 for the whole model file, 557 after two literal filters, 379 for projected query data with coverage | Querying avoided unrelated content. The file uses an unusually convenient one-record-per-line layout. |
| Select the same eight locally or via the graph | 336 for identical sorted JSON projected by either route | Model-visible volume depends on projection. The local parser still touched the file. The bare projection omits coverage. |
| Verify exact wording at a known location | 233 for the original text, 25 for one line with its locator, 48 for the passage reader | The indexed headline paraphrases the source. The note body contains metadata. Check the actual words when they matter. |

These outputs answer related tasks with different metadata. Only the 336-token pair is an equal representation. The graph offers stronger ways to prove population, navigate inverse relationships, and enforce access when the operation supports it. File reading remains useful for individual sources. The next benchmark should charge for guidance, discovery, and repair as well as returned text.

### Understanding and omissions

Before the reader trial, we fixed a question, two decisions, six operative ID and line pairs, and distractors involving similar names, proposals, expired records, and a future requirement. Two fresh Neon Extra High readers received the same handoff request and facts. One saw compact JSON and one saw the tabular form. Each opened its assigned file. Both allowed the $460 pilot under the $480 ceiling, withheld live shipping, and cited all six operative pairs without extras. Both kept the distinct first-import and repeat-import constraints. No runs were excluded. We stopped at the predeclared ceiling. One response per format on one easy task is insufficient to infer an accuracy difference or choose a default for every model.

An injected incomplete draft reference set missed R41 and included the expired R12. Set difference caught both. Moving the effective date from April 7 to April 21 added R15. An answer that cites R44 and forgets one of its two instructions can pass the same check. A record reference proves neither comprehension nor entailment.

## What remains unproven

- In an exploratory engine comparison, staged Markdown link edits and new links could disagree with writing the change and rebuilding a temporary fixture. I repeated the comparison and saw stale forward and reverse relationships, counts, and neighborhoods. This was a Go read-overlay probe, not a web or hosted test. Defer hypothetical graph answers until parity holds. No production change was made.
- Automatic graph planning, access-scoped counts, query repair, and host-level receipts are proposals. The probe uses explicit selections. It does not promise complete coverage of a real KB, enforce client policy, or verify a generic language.
- The next trial should compare current guidance, a generated example alone, and that example with summaries of unexplored edges. Hold instructions, model, privileges, and question constant. Include a renamed type, deep correction, high fan-out, direct note, clipped page, partial error, hidden source, and interrupted write. Grade unsupported conclusions, omitted conditions, and access violations before rounds, tokens, and end-to-end time. Drop automatic counts if a bounded direct read does as well. Reject any mandatory extra step on a known lookup.

## Reproduce

Run from the repository root with Go, Node, and uv. The Python experiment loads the named tokenizer data. The probes only initialize synthetic vaults. One moves a temporary note and deliberately throws afterward.

```sh
work=$(mktemp -d)
materials=docs/efforts/2026-12-24-14-48-agent-interaction/materials
go build -mod=vendor -tags fts5 -o "$work/rzm-cli" .
node "$materials/probe.mjs" "$work/rzm-cli" > "$work/graph.json"
uv run "$materials/lab.py" "$work/rzm-cli" --packets "$work/packets" > "$work/numbers.json"
```

The commands regenerate the fixtures, graph observations, request bodies, decision packets, and token counts. They do not launch a model or replay the separate exploratory overlay check.
