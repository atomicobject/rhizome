# Status

Run `rzm agentic-engineering status`. It reports this branch's efforts, the cross-branch summary from `in-flight`, owed and drift counts, setup gaps, the current user, and a suggested route. Answer the question from it; open `in-flight`, `history`, or `drift` only for the detail the answer needs. When an action is unavailable, say which source was not read and fall back to `query-recipe run --id open-efforts` for the indexed checkout. Confirm its ref before drawing conclusions about the default branch.

## Classify

Use the risk classes in `docs/engineering/review-and-approval.md`; `docs/engineering/README.md` names the other concern documents and their precedence.

- A **clear local fix or bug** combines scope, change, and focused verification in one pass. Take the `implement` route with no effort; the evidence goes in the pull request body.
- **Effort-driven work** takes a spec, a frozen effort, an approved plan, then implementation. Raise a local task to an effort when it reveals a cross-subsystem contract or data migration, constrains future APIs or deployment, needs evidence that does not fit one focused change, or a review or incident changes the intended outcome.
- An unsettled direction takes `explore` first; an unsettled contract takes `specify`.

## Rules that override intuition

- Never reopen a `complete` or `archived` effort. New work against a slice it delivered gets a new effort.
- A spec edited while a `planned` or `active` effort holds it frozen needs a deviation on that effort or an explicit refreeze (`specify`, then `close`).
- When plan approval is required but absent, stop before implementation and name the missing decision. Approval stated in the conversation counts; record it.
- Setup gaps from `status` (bracketed placeholders in `docs/engineering/quality-gates.md` or `docs/engineering/review-and-approval.md`) are settled through `implement` before delivery that depends on them.

## Resume an effort

Load `query-recipe run --id effort-execution-context --input path=<effort path>` with the exact path. Reconcile its status, approval, frozen scope, plan, execution notes, actual delivery, deviations, and closure checklist with the current checkout; name the next unfinished item and reuse still-current evidence. A filed plan establishes neither approval nor completion. Compare its open tasks with Actual Delivered, deviations and dated checks. For a question spanning a decision and several efforts, use the read-only example in `references/decision-evidence.md`. A fresh session does not invalidate approval or require a new plan. An effort that exists only on another branch is read with `show`, labelled with the ref and commit it came from.
