# A query that shows where to go next

Design exploration · 24 December 2026 · Revision 2 · [Experiments and limits](experiments.md) · [First proposal](design.md)

**Make the graph the interface.** Give the agent a live, editable query for the user's question, the part of the graph it has examined, and a short account of the relevant edges it has yet to follow. Let it widen the query, change one assumption, or ask what changed. Keep everything it can already do in code.

The enduring unit is an ordinary query or registered call with its parameters. Its **result is a place to continue working**. A model can start from a question, a selected view, a file, a diagnostic, a record, or another agent's result. The same selection can drive an answer today, a reusable view tomorrow, and a check before a later change. The engine owns identity, coverage, and execution. The model owns relevance and judgment.

## The interaction I would want

> Did Finance ever get the failure alert for F06? Can we close this?

The following is a proposed display over [two actual fixture runs](follow.mjs). The short handles and automatic suggestions are illustrative. They are local labels for ordinary refs and calls, never permissions.

```text
F06   Route failed intake                                  1 exact item
  ← subjects   gap-7   Missing alert                       superseded
                  → violates    R1 Alert Finance
                  ← challenges  objection
                  ← supersedes  correction → late          active as authored

Original    interview L2     “We received no alert.”
Correction  second L3        “The alert arrived late.”
Checks      check-report pending · verify-alert pending
Gap         1 unresolved source

Unexamined  late ← objects · supersedes ×1                  [open]
```

An agent can tell why it should continue. The unanswered question is who received the alert. The last line points to a possible reversal of the account it just read. It can follow that group or ask for the actual query. In the extended fixture it gets this.

```text
+ correction2 → wrong-recipient
+ routing L2   “The late alert went to Support. Finance never received it.”
= verification remains pending
```

A reasonable answer is “No. The delivery log identifies Support as the recipient. Keep the issue open until delivery to Finance is verified.” The old report is worth keeping because it explains the apparent contradiction. In the original fixture the new edge is absent. The available evidence supports late delivery, with the recipient unconfirmed.

This is the improvement I would build toward. **Make the missing follow-up visible at the point where the agent is about to stop.** Fit common cases in one execution by following declared correction links automatically within a budget. Ask the model to choose when two genuinely different interpretations remain.

## Show two scales of the graph

**When the vocabulary is unfamiliar, show the local schema around the question.** Use active types, aliases, descriptions, actual root names, key fields, useful filters, and incoming as well as outgoing links. Include matching installed questions such as recipes. A field should say what it joins on, whether it is a list, and whether narrowing can use an index. Return a runnable selection with variables bound where the identity is known. Expand into the full contract only on request.

**Once the agent has a record or set, show the connections that actually exist there.** Group unseen edges by direction, field, endpoint type, and an optional domain discriminator such as predicate. Show a small sample and whether the count is exact, bounded, or unknown. A schema can tell you that a correction is possible. A count can tell you whether there is a correction worth opening. Zero requires a complete read in the stated scope. A count of edges is different from a count of unique endpoints.

For example, after installing two types in a separate synthetic vault, the same program generated and executed both directions of the following map.

```text
Dispatch         approval → ShippingRelease[]    Kite → QA
ShippingRelease  outgoing → Dispatch[]           QA → Kite   reverse

{shippingRelease(first:5){title outgoing(first:5){title}}}
```

“Which shipments rely on this release?” now has an executable starting point. The link alone cannot certify that QA signed anything. A release-specific workflow owns the policy for that conclusion.

**A second graph of manually registered ways to solve tasks would drift.** Generate these views from the executable schema and catalog. Use optional annotations next to the owning type or reader for meanings the schema cannot infer, such as which edge denotes a replacement or which reader enforces a client policy. Unannotated capabilities still appear with their structural meaning. Never infer a workflow from an arbitrary script's filename.

## Teach planning through the query

The model-facing instruction can be short.

> Start with the most specific reliable key. Nest reads that follow a relationship. Request independent facts together. Inspect incoming changes and outstanding checks before calling something current or complete. Use the source for exact wording. Follow an unexplored branch when it could change the answer. Name any material gap.

For unfamiliar work, let the model inspect a compact execution plan on demand. This is the plan for the example above.

| What is known | What to do | Why |
| --- | --- | --- |
| F06 and its type | Resolve the exact item. Nest inbound claims, objections, corrections, applicable rules, and their checks in one bounded query. | The relationships already determine the order. The agent need not copy intermediate IDs through chat. |
| Claim IDs and their locators | In parallel, read selected passages and check whether another claim modifies the replacement. | Each branch can make progress without the other's answer. Keep both outcomes. |
| Another superseding edge exists | Resolve just those targets, then retrieve any new decisive passages. | This branch depends on the discovered identity. Deduplicate shared targets. |
| No material branch remains | Answer, or qualify a specific unresolved issue. | Repeating the search adds no evidence. |

**Pick the execution mechanism that matches the dependency.**

- Use sibling fields and aliases for compatible graph reads. Let the [query executor](../../../../pkg/ontology/query/execute.go) batch repeated roots and serialize shared inventory work when necessary. Nesting expresses data dependencies. It does not guarantee physical concurrency.
- Use one code execution for data-dependent joins, aggregation, and bounded parallel calls across independent failure domains. Keep optional semantic retrieval separate when its failure would discard required exact results. In the agent host, issue independent connector and vault reads together when authorized.
- Prefer an exact indexed count for totals and a bounded page for detail. If the next edge is cheap and clearly needed, fetch it directly. Counts earn their cost when many branches compete, the graph is dense, or the agent needs an absence check.
- Stop or narrow on ambiguity, clipped evidence, a changed revision, or an exhausted budget. Track visited canonical identities and edge roles to terminate cycles. A canceled or partial branch stays visible. Never fan out one call per row when a set query exists.

The planner can display supported joins, pushed and residual predicates, requested limits, known estimates, and prerequisites. It cannot infer the value of omitted evidence from database cost. An agent can see why a continuation is useful without learning SQLite or scheduling a sequence by hand.

## Query, file, or both

| Need | Prefer | Watch for |
| --- | --- | --- |
| One short, known source | Read it directly if access permits. | Keep context around qualifications. |
| Inventory, date range, counts, incoming links, or an unfamiliar schema | Index-backed query with the narrowest sufficient fields. | Verify coverage, keys, and freshness. |
| Decisive language in a transcript or long note | Resolve the record and locator, then batch the cited ranges. | A source record's content can be metadata. Expand around an exception or ambiguous speaker. |
| Bespoke reasoning over a set | Compute locally. Return the result with the witnesses and exclusions. | Bytes read by a script and tokens sent to the model are different quantities. |
| Restricted audience | Use an approved scoped reader for the entire path. | A direct file, unfiltered query, count, or diagnostic can disclose more than the audience permits. |

Supply what the agent would otherwise reopen the file for. If a query already returned the decisive passage, its location, and enough context, the model can cite it immediately. A whole-file reread is justified when the wording or context could change the conclusion. The [file comparison](experiments.md) gives no basis for a blanket preference against file reads.

## Keep the evidence through the answer

A runtime result has two independent parts. Keep the script's chosen data and a bounded record of important operation outcomes. Capture the latter at validation and dispatch, before projection, on exceptions, and when output spills. Summarize only unresolved conditions. Clean lookups need no extra round.

- **Resolution.** Distinguish a shared host file, an embedded record, a domain ID, and an ambiguous target. A successful, complete query can match the wrong population. The co-located F06 and F07 example in [the probe](probe.mjs) is a release check for any automatic plan.
- **Completeness.** Preserve per-root coverage, cursors, withheld or missing inputs, degradation, and field-level errors alongside useful data. Track which material came from current records, captured views, or explicit hypothetical reads.
- **Synthesis.** For consequential handoffs, let the agent select the operative conditions and compare that set with the refs used in its draft. Return the omitted and inapplicable refs with short original excerpts. A citation to a sentence containing two requirements can still omit one. The model must check each condition, the summary against the details, and the reverse direction for unsupported claims. This is optional on a lookup.
- **Effects.** A planned change, a committed write, and an unknown outcome require different responses. Keep effect and receipt information even when a later statement throws. After a write, rerun the relevant selection on fresh data and show the difference. Verify the intended inbound link still resolves. Never infer authorization from a suggestion or replay an uncertain operation.

## Stay current by construction

Make discovery a projection of the same executable descriptors used for dispatch. Keep a single owner for every fact.

| Owner | Generate from it | Failure to prevent |
| --- | --- | --- |
| [Operation catalog](../../../../pkg/app/agentapi/catalog.go) and handler registrations | Names, inputs, effects, transport availability, examples, and recovery hints | A task exists in one interface but silently vanishes in another. |
| [Compiled query schema](../../../../pkg/ontology/query/discovery.go), field capabilities, and indexed relations | Roots, fields, link direction, target type, binding, accepted operators, and actual local edges | An old skill guesses the root, or a link filter widens to the containing file. |
| Recipe, view, and module declarations | Local questions, parameter types, required inputs, explicit effect and policy boundaries | A tool that is installed but unusable gets advertised as runnable. |
| Current host, principal, trust, and index state | Which operations and results are visible and executable now | A cached suggestion grants access or reveals a restricted name. |

Require every new operation to register a contract or an explicit exclusion with its owner. Extend the existing [CLI coverage check](../../../../cmd/agent_code_test.go) to test each host's allowed projection. Generate examples from the same schema, compile them, and execute ready reads on fresh fixtures. Test renames, removals, newly installed modules, a stale client, and forbidden scopes. Validate declared semantics against positive and negative examples. The runtime still has to enforce actual behavior.

Cache stable contracts by their version and the vault's schema and module revisions. Bind data continuations to the scope and revision they observed. Recheck permissions and readiness at use. If a reference or plan no longer resolves, regenerate the affected part and show what changed. Never silently reinterpret a stale write. Keep skills for judgment, workflow conventions, and domain examples. Delete duplicate command lists once the generated replacement works.

## The first implementation I would fund

1. **One useful answer on entry.** Generate a task-local map, one working GraphQL or recipe example, and a precise repair for an invalid name. Keep the known-call path unchanged. Start with schema evolution and exact embedded identity tests.
2. **Unexplored relationships.** Add an opt-in grouped summary on the returned set, backed by existing indexed counts where possible. Keep script-visible JSON. Render flat repeated rows compactly for the model. Carry failures and mutation receipts out of band.
3. **Repeat a question under different conditions.** Reuse the same query plus variables and the original evidence scope. Ask “what changed since Tuesday?” or “which shipments lose their only approval if this release is withdrawn?” For existing revisions, rerun and compare by canonical identity. For hypothetical edits, use an isolated copy until every supported read agrees with an actual reindex. Current overlay link results failed that test.

Keep the [first proposal's](design.md) ordinary calls as the wire representation. Defer a new query language, permanent session, cross-operation transaction, and hand-authored task planner. The ambitious part is making every newly installed relationship useful on the first question, then letting the agent discover how its answer could be wrong.
