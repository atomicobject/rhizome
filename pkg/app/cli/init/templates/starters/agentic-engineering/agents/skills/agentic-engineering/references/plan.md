# Plan

Deliverable: an executable plan written into the effort's Plan section: current gap, owning modules and contracts, delivery batches with exit evidence, tests, documentation, and validation. Shape batches with `references/batch-plan-template.md`. Load `query-recipe run --id effort-execution-context`, then `query-recipe run --id frozen-spec-index-pack` for each frozen spec, and `query-recipe run --id decisions-touching --input path=<effort path>` so accepted decisions stay constraints rather than questions; compose those recipe calls (and any batched `rzm.files` reads for cited notes) in one inline `rzm agent code execute <<'JS'` call (`rhizome` skill's code-mode reference) and project only the needed fields plus pagination/errors instead of running them one CLI turn at a time.

Consult `docs/engineering/architecture.md` when placing code or crossing a boundary, `docs/engineering/testing-policy.md` when choosing evidence layers, `docs/engineering/documentation.md` for the documents the change must carry, and `docs/engineering/release.md` when the plan touches branching or shipping.

<!-- rzm:skill-slot id="integration-map.additional-dimensions" mode="extension" -->
<!-- /rzm:skill-slot -->

## Open choices

Record each unresolved formative choice (a schema, public contract, ownership boundary, or reusable pattern) as a `proposed` decision on the effort with `decision-record`, stating the question and your recommendation. Present them to the user together, numbered, one recommendation each. When later batches depend on one, either fix it in a "Contracts fixed by this plan" list the user approves, or put it in an early batch whose exit requests `foundation-review`.

<!-- rzm:skill-slot id="architecture-decisions.additional-checks" mode="extension" -->
<!-- /rzm:skill-slot -->

## Parallel lanes

When batches are independent, a plan may split them into lanes, each in its own worktree and branch with a written brief: owned files, unique ports for anything that listens, a commit after every deliverable, focused tests only, and no push. One integration checkout merges the lanes and runs the full gate once, serially.

Decision boundaries: the human owns unresolved product, architecture, and approval decisions per `docs/engineering/review-and-approval.md`. With an approved plan, record routine choices in Execution Notes and revise the plan only for a material change, with the user's confirmation and a recorded deviation.
