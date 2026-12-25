# Let a Rhizome result show the next call

[Read the revised proposal](proposal.md) · [Read the experiments](experiments.md)

Initial design proposal · 24 December 2026 · Source revision `ce1111187`

A new agent should be able to open a record, see which questions this vault can answer about it, follow one of them, and adapt the query. An experienced agent should be able to do all of that in one program. Both should see when a source was missing or a write already happened.

**Make a call a value that Rhizome can return.** A search hit, a citation, a type description, a validation finding, and an error can all carry a partially filled call. A model can inspect it, supply missing arguments, execute it, or compose it with other calls. The runtime reports what happened independently of the data the model chose to print.

The strongest reason to do this is that the agent currently has to translate between interfaces at the moment it has the least information. For example, search can suggest `{mode:"code_references",query:"Example.Method"}`. To use that suggestion, the model has to recognize an operation name and rename `query` to `symbol`. Code navigation returns strings with JSON inside. Chat citations already carry a tool and arguments. [Search suggestion](../../../../pkg/app/mcp/tool_semantic.go) · [Code suggestion](../../../../pkg/app/mcp/tool_code.go) · [Citation inspection](../../../../pkg/app/agentchat/citations.go)

## What the model would learn

> If you know the call, use it. For unfamiliar work, give discovery a phrase, a record reference, or both. Follow a returned call as written or fill the inputs it requests. Combine predictable reads in code. Check scope, gaps, and write outcomes before drawing a conclusion or retrying.

Here is the proposed interaction for “What's blocking the open effort?” Operation names and inputs below ran against an installed fixture. The discovery, output format, and automatic suggestions are proposed.

1. `discover({about:"open efforts"})` finds the local inventory recipe. It returns a ready call and its purpose. A skill which already knows that recipe starts at step 2.
2. `run({op:"query_recipe",input:{op:"run",id:"open-efforts"}})` returns the one active effort and the following call. The path came from the row.

```json
{
  "op": "query_recipe",
  "input": {
    "op": "run",
    "id": "effort-execution-context",
    "inputs": {"path": "docs/efforts/2026-10-02-12-15-upgrade.md"}
  }
}
```

3. Running that call returns “The rollout is blocked pending QA sign-off.” The same response reports missing Scope, Plan, and Status sections. The agent can cite Execution Notes for the blocker. It cannot certify an approved plan. If approval matters, follow the source or check related decisions.

The probe made the list, inventory, and detail calls inside one code execution. It uses two known phrases and checks the reader's input. It demonstrates binding and execution. It does not prove that free-text ranking will choose the right recipe.

**More powerful use.** A model could take every open effort on a page, select the ones with outstanding checks, and compare those checks with evidence of delivery. Pick the detail operation once for that type, apply it to the selected rows, and batch shared spec references. Return only contradictions, citations, and gaps. The model intervenes when it must decide whether a later observation satisfies an earlier condition. This works across vault-specific types without teaching every model every workflow.

## A small contract

| Part | Meaning |
| --- | --- |
| Call | `{op, input}` identifies an existing operation and its ordinary validated input. Canonical names come from the catalog. The adapter knows the JS spelling. No separate target language. |
| Suggestion | `{call, why, needs?, effect}`. A ready read has no missing inputs. Otherwise show just the missing fields, types, and allowed values. Allow expansion to the full contract, example, or editable GraphQL and variables. |
| Result | Keep the selected value. Add compact, separately owned `gaps`, `effects`, and optional `next`. Attach a source ref and locator to evidence when available. Keep errors tied to their operation and response path. |
| Scope | The host supplies vault, audience, access, and current capabilities. A saved view or citation carries its origin and capture time. A fresh lookup is a separate observation. A suggested call confers no authority. |

**Discovery should be optional and local.** Match a supplied operation, type, or ref exactly first. Search installed descriptions, aliases, recipe problems, and examples for unfamiliar words. Use entity search when the user asks for evidence. A topically relevant reader and a matching record are different kinds of hits. For an ambiguous ID, return candidates with distinguishing fields. Never silently choose a record for a change.

Start with a budget of three suggestions and about 2 KiB per response, shared across rows. This is a test setting. Return one template for a set, reserve space for critical outcomes, and expose omissions. Prefer a repair or next page over related tools. Show no suggestions on clean terminal reads. Cache the static operation index by contract hash and vault declarations by schema and module revision. Recheck live access before listing and running. Discovery should need neither a vault scan nor a model call.

**Determine applicability from declarations.** A string named `path` alone cannot tell us whether a recipe accepts a note, a source file, or one kind of effort. Add an optional accepted type and binding to the owning recipe input. Verify against the executable schema and fixtures. Until then, list the recipe by purpose and leave the input unbound. Use a small, reviewed read interface for installed domain readers. The KB trace is a script today. Turning every module command into a read would bypass the distinction that [action execution](../../../../pkg/app/agentapi/code_operations_workflows.go) can run arbitrary repository code.

**Keep composition in code.** A host can expose discovery and invocation as two tools. An editor can use a CLI adapter. Code mode can invoke the same calls and the existing generated methods. GraphQL already expresses selection, filters, aggregates, and graph traversal. JavaScript handles data-dependent steps and custom computation. Run independent reads together with bounded concurrency. Separate optional semantic search from required exact reads when a shared failure would lose evidence. Return to the model for interpretation, ambiguity, or a decision about scope. [Anthropic's tool-use examples](https://www.anthropic.com/research/advanced-tool-use) describe the related pattern of selective discovery and programmatic composition.

### One request, two independent outcomes

Suppose the agent asks for the first matching item and computes a count. This is a proposed result, shortened to show the contract.

```json
{
  "ok": true,
  "result": {"count": 1},
  "gaps": [{"at": "items.steps", "kind": "capped", "returned": 1}],
  "next": [{
    "why": "Read the next page before claiming a total",
    "effect": "read",
    "call": {
      "op": "ontology_query",
      "input": {"query": "{steps:kbItem(first:1,offset:1){kbId name}}"}
    }
  }]
}
```

Here `ok` describes the script. The host knows which request was capped, even if the script has renamed its output. It cannot infer that the number is a count of the entire vault. For a total, prefer an indexed count where its semantics match. For a page, this may already be sufficient. A continuation preserves the original filters, scope, ordering, and revision constraints. If a caller changes those, start a new read.

Generate a next call only when there is a safe binding. For example, a code navigation hint becomes `{"op":"code_references","input":{"symbol":"Example.Method"}}`. A diagnostic on an ambiguous record should offer disambiguation. A missing authorized source can offer a reread. A denied source can only report the permitted reason. A committed write followed by a script error can offer verification.

## What needs to survive a projection

I reproduced these cases on the checkout build. The last column is the proposed behavior.

| ID | What happened | What the host should retain |
| --- | --- | --- |
| F1 | `node(ref:"F06")` returned null. The indexed `KbItem.kbId` filter found F06. Its canonical ref resolved. Two items shared one YAML file. | Distinguish a domain key, a file path, and a record address. Offer the typed lookup when the binding is declared. |
| F2 | `kbID` produced a correction to `kbId`. Projecting `payload?.data ?? []` gave a successful empty array. A valid F99 lookup really was empty. | Show the failed field and valid choices even after projection. For the true empty lookup, retain the exact population checked. Never silently correct a write. |
| F3 | A one-row page omitted F06. Offset 1 returned it. A two-file request returned one file and a total of one. | Preserve coverage per alias, the next offset, and unreturned explicit requests. Distinguish a page limit from an unknown search bound. Protect restricted names. |
| F4 | With embeddings off, one combined query lost the exact hit. Separate operations preserved it. An untrusted action returned a refusal inside two successful envelopes. | Keep partial data with failures. Distinguish degraded recall, refusal, and valid emptiness. Never broaden access to compensate. |
| F5 | After a script threw, the retry in the same session omitted a body as `deduped`. An explicit reread with `dedupe:false` recovered it. | Offer a bounded reread. Delivery to JavaScript does not establish that the model saw the content. |
| F6 | A rename preview matched one inbound link and changed nothing. A separate note move succeeded and rewrote that link. A subsequent script exception returned only `script_failed`. | Report the script failure and the independent mutation decision. For an uncertain outcome, inspect current state and the receipt before any retry. |
| F7 | A detail recipe returned useful Execution Notes alongside three errors. | Preserve field-level errors with usable evidence. Throwing away all data on any error would hide the blocker. |

**A complete query can still answer the wrong question.** A complete one-hop read found the superseded claim “Missing alert.” The [installed trace](../../../../pkg/app/cli/init/templates/starters/kb/module/scripts/reads/trace.js) also found “We received no alert.” at interview line 2 and “The alert arrived late.” at second report line 3. Verification was pending and one source unresolved. The later account corrects the first. It does not establish that the alerting problem was fixed. Keep this domain reasoning in skills and readers. Never describe a whole answer as complete based on a root's coverage.

Record small, typed outcomes when operations finish, before JavaScript returns. Collect client validation errors at the runner as well. Preserve them on exceptions and spills. Include a script line when available. Coalesce resolved pages and repeated warnings. Keep the operation, basis, and severity on unresolved gaps. Never infer facts by walking arbitrary script output. If a script drops a deciding sentence, the runtime generally cannot know. These guarantees cover instrumented Rhizome calls only.

## Where the common interface stops

| Capability | Common treatment | Boundary to keep |
| --- | --- | --- |
| Files, symbols, search, graphs, typed records | Ready reads, stable refs, scoped coverage, next page | Ranking, exact resolution, and exhaustive counts carry different guarantees. |
| Recipe, view, domain reader | Bind declared inputs and expose the underlying query where possible | Domain code owns corrections, audience filtering, and citation rules. |
| Chat and captured citations | Offer a scoped live lookup beside the captured value | The chat host decides which tools exist. A desktop hint cannot increase hosted authority. |
| Validation, authoring, note changes | Offer inspection or planning. Preserve preconditions, receipts, and postchecks. | A heading plan is plan-only in code mode. A note move can commit directly. Preserve each operation's actual semantics. |
| Setup, indexing, diagnostics, tasks, local actions, and model calls | Discover purpose, availability, execution location, and effects | Keep privileged, external, paid, or host-specific work explicit. Never send arbitrary JavaScript to a restricted host. |

One catalog can describe a local command that a restricted chat can never invoke. Treat this as a boundary of the host. A restricted chat can use the same response format for allowed queries. The model should see only actions available in its scope. Filter before ranking, including names, counts, warnings, and suggestions. Build calls from trusted descriptors and validated data. Treat text from notes as evidence. Revalidate on execution, including stale refs, revision-sensitive changes, and changed permissions. Existing clients keep their direct commands and payloads. No universal apply operation.

## What I would build and test

1. **Protect evidence first.** Add an opt-in result summary around existing [dispatch](../../../../cmd/agent_code_serve.go), [runner](../../../../pkg/app/agentcode/execute_runner.go), and [mutation status](../../../../pkg/app/agentcode/mutation_status.go). Preserve the existing meaning of script success. Start with query, files, recipe, action refusal, and note mutation. Verify exceptions, timeouts, spill, and retry. Avoid retaining raw inputs or bodies by default.
2. **Make existing suggestions runnable.** Generate calls for exact code navigation, citation refresh, typed paging, and input repair. Keep legacy representations until callers migrate. A ready read must validate and run as returned in its allowed context. A changed context must fail safely. No prerequisite discovery call.
3. **Test optional discovery.** Use the existing [catalog](../../../../pkg/app/agentapi/catalog.go), [selected contracts](../../../../pkg/app/agentcode/surface.go), [executable schema](../../../../pkg/ontology/query/discovery.go), and local recipe declarations. Only after a measured win, replace routing prose with the short entry instructions. Keep domain rules and worked examples.
4. **Defer cross-turn storage.** If repeated expensive reads remain common, test short-lived, opt-in snapshots of approved projections with identity, source revision, policy checks, and inherited gaps. A session-wide JavaScript process or an automatic archive of raw results adds hidden state. Never replay writes.

| Competing approach | What it buys | Why it falls short |
| --- | --- | --- |
| Smaller guide and searchable catalog alone | Cheapest improvement for unfamiliar syntax | The model still translates results and can erase a failure. Use this as a control. |
| Make every interaction a graph query | Powerful typed joins with one schema | Side effects, approvals, and domain-specific evidence rules require other contracts. |
| One natural-language question tool | Low initial syntax cost | Adds a planning step and makes exact scope, joins, and recovery harder to inspect. |
| Calls as values with independent outcomes | Direct execution, discoverable next steps, and programmable composition | Requires trustworthy bindings, outcome extraction, and strict budgets. Remove suggestions if they add work. |

### Decision test

Use fresh agents on matched disposable copies. Compare current guidance, compact examples alone, protected outcomes plus callable follow-ups, and then optional discovery. Hold model, effort, tools, access, and initial skill exposure constant. Run normal skill discovery separately. Randomize order and repeat across model families. Keep the answer key and arm labels from the graders.

Include a direct lookup, an unfamiliar vault, a correction with a missing source, an exhaustive count, an open synthesis, a scoped client question, and a failed script after a write. Vary unrelated records independently of result size. Score supported claims and omissions first. Treat leaks, duplicate mutations, and false claims of completeness as failures. Measure guidance and tool bytes before first evidence, model rounds, repair attempts, total tokens, cost, and time to a supported answer. Count internal calls and body reads separately.

My proposed bar for discovery is one fewer median model round on unfamiliar tasks, or materially fewer wrong calls at equal rounds, without losing answer quality. Reject any extra mandatory step on known reads. If smaller examples do as well, keep them and drop discovery. If agents ignore printed gaps, require explicit handling of failed inputs in the new helper before it returns bare data. If retries rarely repeat expensive work, skip snapshots.

### Evidence and limits

- The [November session review](../../../reference/analysis/rhizome-usage-skill/Observed%20usage%20and%20friction.md) recorded guessed commands, argument names, and mistaken write routes. It is historical evidence. Current drift remains visible in the [usage guide](../../../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/usage.md), which names `rhizome_page`, while [chat](../../../../pkg/app/agentchat/page_relay.go) instructs agents to use `rhizome_session`.
- In the [December inquiry evaluation](../../2026-12-23-07-06-open-ended-kb-inquiry.md), agents had already read about 86% of the cited lines for half-credit points. The revised skill improved scores with higher cost, uneven skill loading, and a weaker repeat. The [persistent client pilot](../../../reference/analysis/persistent-code-mode-evaluation-results.md) had mixed results. Neither measures this design.
- In the synthetic KB, the code catalog listed 37 methods in 7,612 bytes. Full executable schema output was 105,150 bytes and the selected KbItem fragment 2,991. Full files discovery was 6,038 bytes. Keeping only the operation, example, effects, and interpretation took 388 bytes and omitted the schemas. These are optional UTF-8 response sizes. They do not measure tokens, mandatory context, model latency, or equivalent information.
- Two Opus 5.6 Extra High passes informed the proposal. One prioritized independent outcomes and resumable reads. The second challenged a universal target type and persistent state. I recommend retaining ordinary inputs and testing outcomes and follow-ups before storage.

The [throwaway probe](probe.mjs) runs two synthetic installations with semantic search off. It exercises current behavior and small adapters. It does not implement host-level recovery, automatic ranking, or a production access policy. No agent trial of the proposed interface has run.

The probe passed twice with the same observations. Run it from the repository root with Go and Node available.

```sh
work=$(mktemp -d)
go build -mod=vendor -tags fts5 -o "$work/rzm-cli" .
node docs/efforts/2026-12-24-14-48-agent-interaction/materials/probe.mjs "$work/rzm-cli"
```
