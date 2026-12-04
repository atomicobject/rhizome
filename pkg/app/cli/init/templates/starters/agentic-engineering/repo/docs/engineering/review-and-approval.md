# Review and approval

Consulted when classifying risk, finding an approver, reviewing a change, deciding what an authorization phrase permits, and recording owed checks. Used during specification, planning, review, and closure.

## Risk classes

Effort-driven work is work that changes behavior across a boundary, introduces a durable contract, carries material uncertainty, needs several phases, or has meaningful rollback or operational risk. It gets a spec, a frozen effort, an approved plan, then implementation.

A clear local task is everything else. It combines scope, change, and focused verification in one pass without an effort.

## Approval

An effort-driven plan needs explicit approval in chat before implementation, recorded on the effort when a current user is configured. An approved plan authorizes all covered steps: resolve routine implementation choices and continue, and ask only for a material decision outside that authority or an unauthorized destructive action.

## Review stack

Replace each bracketed value with this team's practice. A bracketed value is a setup gap, never a step to invent; until it is filled, the agent reviews the full diff against the frozen scope itself and says which steps are unconfigured. Steps run in table order, and each round is recorded under its ledger name.

| Step | Run | Stop when | Ledger name |
| --- | --- | --- | --- |
| Automated review | `[review tool or command]` | `[score or state that ends the step, and a round limit]` | `[ledger name]` |
| Independent review | `[how to request a reviewer that did not write the change]` | `[stop rule, and a round limit]` | `[ledger name]` |
| Human review | `[who reviews which areas]` | `[approval rule]` | `[ledger name]` |

## Authorization modes

A phrase the user says grants exactly what its row permits. Replace the bracketed rows with the phrases this team uses; the last row applies when no phrase was said.

| Phrase | Plan approval | Open PR | Merge |
| --- | --- | --- | --- |
| `[phrase]` | `[what it approves]` | `[yes / no]` | `[yes / no / when a named gate passes]` |
| `[phrase]` | `[what it approves]` | `[yes / no]` | `[yes / no / when a named gate passes]` |
| No phrase | Explicit approval in chat | When asked | A person merges |

## Owed check kinds

An owed check is a check only a person can do after closure, recorded as an assigned action item on the effort that starts with its kind in bold. Replace the bracketed rows with the kinds this team uses, for example click-through, live run, install, soak, or decision.

| Kind | Means |
| --- | --- |
| `[kind]` | `[what the person does, and what counts as done]` |
| `[kind]` | `[what the person does, and what counts as done]` |

## Pauses

A pause for foundation review is requested by the plan when an early phase fixes APIs, data shape, or ownership that later phases depend on. It is not a standing rule after every phase.

## Escalation cues

Raise a local task to an effort when it reveals a cross-subsystem contract or data migration, would constrain future APIs or deployment, needs evidence that does not fit one focused change, or a review or incident changes the intended outcome.

## Team extensions

Replace the setup gaps. Name approvers by area, the review expectations for each risk class, branch protection, and any change that always needs a second person.
