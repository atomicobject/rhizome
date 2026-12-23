# Review and approval

Consulted when classifying risk, finding an approver, reviewing a change, deciding what an authorization phrase permits, and recording owed checks. Used during specification, planning, review, and closure.

## Risk classes

Effort-driven work is work that changes behavior across a boundary, introduces a durable contract, carries material uncertainty, needs several phases, or has meaningful rollback or operational risk. It gets a spec, a frozen effort, an approved plan, then implementation.

A clear local task is everything else. It combines scope, change, and focused verification in one pass without an effort.

## Approval

An effort-driven plan needs explicit approval in chat before implementation, recorded on the effort when a current user is configured. An approved plan authorizes all covered steps: resolve routine implementation choices and continue, and ask only for a material decision outside that authority or an unauthorized destructive action.

## Review stack

Steps run in table order, and each round is recorded under its ledger name in the effort's Review Ledger, or in the pull request body for a local fix. Review the full diff yourself as well; for a visual change, inspect the screenshots yourself.

| Step | Run | Stop when | Ledger name |
| --- | --- | --- | --- |
| Council, when a spec or plan asks for one | Three reviewers from different model providers score the spec, plan, or concepts out of 10 against a stated bar | Every reviewer scores about 9, or the scores plateau; the score table goes in the pull request body under `## Council review` | `council` |
| Sol loop | The `sol-loop` skill: a GPT Sol reviewer reviews the full diff, the lead fixes accepted findings, repeat | Sol approves; 3 rounds by default, up to 5 for effort-driven or risky changes | `sol-loop` |
| Greptile | `greptile review --json` from the branch after every push; commit fixes and rerun | It scores the current head 5/5 with no unresolved comments. When a large diff keeps producing narrower findings, Drew decides whether to stop after one final review | `greptile` |

When successive rounds find different failures of the same assumption, test that assumption before adding another special case. Write down what the design relies on and the smallest example that could disprove it. If it fails, change the design or fall back to the established behavior. Keep the example as a regression test.

## Authorization modes

| Phrase | Plan approval | Open PR | Merge |
| --- | --- | --- | --- |
| `full stop` | Approves the plan for the requested work; record Drew's words under Plan Approval | Yes, once the review stack and local gates pass | No. Hand it over once CI is green, ready and unmerged for Drew |
| `full send` | Approves the plan for the requested work; record Drew's words under Plan Approval | Yes | Yes, squash-merge once the merge gate below passes |
| No phrase | Explicit approval in chat | When asked | Drew merges |

## Owed check kinds

| Kind | Means |
| --- | --- |
| Click-through | Drew walks the named screens in the packaged Rhizome Desktop app or the browser UI and confirms the behavior, with screenshots when the effort asks for them |
| Live run | A real run that tests could not cover, such as `rzm trust` on a real repository or a scheduled task firing on its schedule |
| Install | `make desktop-install-dev` from the primary checkout after the merge, then a check that the installed app shows the change |
| Soak | The change runs for the named period, such as three days on the Mac mini, and its logs show no regression |
| Decision | An open question only Drew can answer, recorded as a proposed decision |

## Pauses

A pause for foundation review is requested by the plan when an early phase fixes APIs, data shape, or ownership that later phases depend on. It is not a standing rule after every phase.

## Escalation cues

Raise a local task to an effort when it reveals a cross-subsystem contract or data migration, would constrain future APIs or deployment, needs evidence that does not fit one focused change, or a review or incident changes the intended outcome.

## Team extensions

Drew Colthorp approves effort-driven plans; record approval in `plan-approved-by` (the configured current user is a note-backed `Person`). Use an effort for changes to a subsystem invariant, ontology schema semantics, persisted data or SQLite schema, generated init behavior, or what a release publishes and where. Mechanical edits that preserve those contracts, such as a typo in a template or hardening a release script without changing what it publishes, stay local tasks. Use `foundation-review` when a plan's Phase 1 fixes a public API, schema, or ownership boundary that later phases depend on. A pull request is ready to merge only when Greptile scores its current head 5/5 with no unresolved comments, you have reviewed the full diff yourself, and CI is green. Run `greptile review --json` from the branch, commit fixes, and rerun it after every push. Greptile also reviews the pull request on GitHub and names the last commit it reviewed in its comment; a score counts only for that commit. Conventional Commits. Stage only what the conversation changed, and never revert, clean, or stash unrelated diffs or untracked files; assume they are in-progress work.
