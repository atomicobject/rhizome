# Close

Deliverable: the effort closed on its branch, before its pull request opens, so the closure lands in the same merge as the work. Return to `implement` if feature work remains.

## Align

Load `query-recipe run --id closure-drift-pack --input path=<effort path>` and `rzm agentic-engineering drift` for the effort (or compose both with `rzm.actionRun` and `rzm.queryRecipe` in one inline `rzm agent code execute <<'JS'` call). Compare delivered behavior, tests, docs, and the effort's claims against the frozen scope, judging test evidence by `docs/engineering/testing-policy.md`. Run `rzm agent validate frozen-scope-drift`; its findings are a closure gate. List findings first (missing criteria, unsupported claims, stale links, unrecorded deviations, evidence gaps) and classify each as a safe fix, needs decision, historical, pre-existing, or out of scope.

<!-- rzm:skill-slot id="alignment.additional-context" mode="extension" -->
<!-- /rzm:skill-slot -->

## Reconcile durable docs

When reusable knowledge changed, update its smallest durable home (the governing spec, a reference doc, code-adjacent rationale, or a `docs/engineering/` document when team policy changed), per `docs/engineering/documentation.md`. Cite the finding or deviation each edit resolves. Effort-specific rationale stays in Execution Notes.

<!-- rzm:skill-slot id="reconciliation.additional-targets" mode="extension" -->
<!-- /rzm:skill-slot -->

## Record and close

1. Fill Actual Delivered with verified outcomes, including partial ones, and Deviations with each difference from the plan and its authority.
2. Check each Closure Checklist item that is true. An item left unchecked needs a carry-forward reason and the authority for it.
3. Turn every check only a person can do (click-through, live run, install, soak, a pending decision) into an owed check under `## Owed Checks`: `- [ ] **<Kind>**: <what to do> #action-item` with `assignee::` and, when known, `due::`. The kinds are the team's, from the Owed check kinds table in `docs/engineering/review-and-approval.md`. An owed check with an assignee does not block closing: it stays open and assigned, and you name it when you report.
4. Run the preview and check that it matches what was verified as delivered. When the user asked to close this effort ("close it out", "mark it done"), that approves the edits: apply them without asking again, then report what changed. When they did not ask, show the edits and wait for approval. In both cases stop first for a decision only a person can make: an unresolved Align or `frozen-scope-drift` finding, an item to carry forward, a material deviation, or an owed check without an assignee.

```bash
rzm agentic-engineering effort-close --effort <id or path> --satisfy <story-id>,<story-id> [--pull-requests <N>] [--carry-forward "<reason and authority>"]
rzm agentic-engineering effort-close ... --dry-run false --plan <plan from the preview>
```

Closing comes before the pull request exists, so leave out `--pull-requests` then and rerun `effort-close --effort <id> --pull-requests <N>` once the number exists; it only adds the number. Pass the bare number (`41`): in a shell, `#41` starts a comment and drops the rest of the line. It refuses while Actual Delivered is empty, closure items are unchecked without a carry-forward reason, or an owed check has no assignee. Name in `satisfy` only stories whose whole applicable scope was delivered and accepted; it lists the ones left open.

   `effort-close` closes Markdown `EffortNote` records only. For an HTML `EffortWorkspace`, do steps 1 to 3 in the work log its entry links, then edit the entry's `rhizome-metadata` JSON by hand on the branch: `status` to `complete`, `closed-at` to the UTC time, and `pull-requests` once the number exists. Set each fully delivered frozen story to `status:: satisfied` in its spec yourself; after the merge, `settle` lists any you missed.

5. Commit the closure with the work, under `docs/engineering/release.md` and `docs/engineering/quality-gates.md`. The pull request body carries why, what changed, verification, the review ledger summary, and the owed checks. Completion does not authorize merging; `docs/engineering/review-and-approval.md` says who merges.

## Friction

When the effort hit the same friction more than once, name the recurrence, the evidence, and the smallest durable improvement (a test, script, template, validation rule, or skill change) in the pull request body. When the compounding add-on is installed, its skill owns capturing it.

<!-- rzm:skill-slot id="routing.additional-compounding" mode="extension" -->
<!-- /rzm:skill-slot -->

Decision boundaries: the human accepts completion, material deviations and carried-forward items. A request to close accepts completion only. Present closure-blocking decisions one at a time with a recommendation; settle mechanical updates yourself.
