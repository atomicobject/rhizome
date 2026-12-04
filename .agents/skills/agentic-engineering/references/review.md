# Review

Deliverable: the change has passed every step of the team's review stack, and each round is recorded. The stack, each step's stop rule, and its ledger name come from the Review stack table in `docs/engineering/review-and-approval.md`. When that table still has bracketed placeholders, review the full diff yourself against the frozen scope and say which steps are unconfigured.

1. Run the steps in table order. Each reviewer gets the diff, the frozen scope or the bug's evidence, and the bar it must meet, not your conclusion.
2. Before acting on a finding, check it against recorded decisions (`query-recipe run --id decisions-touching --input path=<effort or spec path>`). A finding that contradicts an accepted decision is reported to the user with the decision, not fixed.
3. Fix accepted findings, rerun focused checks, and run the next round until the step's stop rule holds. A step that keeps finding new, narrower problems on a large diff stops at its rule's limit; report the remaining findings and run its final check if the rule names one.
4. Record one row per round in the effort's `## Review Ledger` table (round, reviewer, verdict or score, open findings, head commit). For a local fix, put the same rows in the pull request body.

Councils, design hill climbs, and any review with numeric scores follow `references/scored-rounds.md`.

Decision boundaries: reviewers advise; the plan's authority covers routine fixes. A finding that changes scope, behavior, or a recorded decision goes to the user.
