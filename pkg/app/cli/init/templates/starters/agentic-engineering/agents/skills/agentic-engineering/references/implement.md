# Implement

Deliverable: the approved slice, or the clear local fix, with focused evidence and material deviations recorded as they happen. Given an effort, load `query-recipe run --id effort-execution-context` for approval, frozen scope, plan, execution notes, and checklist. For a substantive change, load `query-recipe run --id runtime-code-evidence-pack` for a known code path or `query-recipe run --id runtime-note-code-evidence-pack` for a known code-linked note when it could expose a constraint.

<!-- rzm:skill-slot id="inputs.additional-context" mode="extension" -->
<!-- /rzm:skill-slot -->

Execute each approved batch through implementation, focused verification, and routine corrections. A checkpoint records progress; it is not an approval gate. At a batch exit, append to Execution Notes (UTC, second precision) the outcome, checks, remaining gaps, and next action. Follow the plan's experiment stopping conditions and rethink an approach that keeps failing instead of tuning it further.

Consult `docs/engineering/testing-policy.md` for coverage, `docs/engineering/architecture.md` when a change crosses a boundary, and `docs/engineering/documentation.md` when the slice changes reusable knowledge; update only its smallest durable owner. For a precise requirement link in code or tests, follow the traceability section of `references/specify.md`.

<!-- rzm:skill-slot id="docs.additional-traceability" mode="extension" -->
<!-- /rzm:skill-slot -->

## Gates

Run the gates in `docs/engineering/quality-gates.md` for the changed surface, using its safe-to-run list without asking, and report exact commands and results. Consult `docs/engineering/release.md` when a gate is a release condition. A bracketed placeholder there is a setup gap, never a command to invent: find the commands the repository already runs in its build files, package scripts, and CI workflows, propose one per placeholder with where you found it, and record the ones the user confirms. Reuse a result while the files it covers are unchanged. Use validation `fixPlan` and `nextActions`: apply safe in-scope fixes and classify the rest as needs decision, historical, pre-existing, or out of scope.

## A clear local fix or bug

No effort. Reproduce, fix at the cause, add the focused test, run the gates and the team's review stack (`references/review.md`), and put the evidence in the pull request body: why, what changed, and verification. If the fix shows the intended behavior is wrong or has drifted, take `specify` instead of patching around it.

Decision boundaries: candidate context, a failing guess, or a new architectural idea is not accepted behavior without approval. Routine refactors, test repairs, and review fixes within approved behavior keep the plan's authorization. Effort status changes only in `close`.
