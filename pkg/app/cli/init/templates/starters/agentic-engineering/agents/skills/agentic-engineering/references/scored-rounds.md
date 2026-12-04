# Scored rounds

One procedure for councils on a spec or plan, review loops with scores, and design hill climbs. A round is: reviewers score the same artifact against the same rubric, the lead fixes or revises, and the ledger records the result.

- **Reviewers**: several independent reviewers, ideally from different model families or people. Each sees the artifact, the rubric, and the prior round's open findings, never the other reviewers' scores.
- **Rubric**: fixed before round one, with named categories and a scale. Changing it starts a new ledger.
- **Ledger**: one row per reviewer per round (round, reviewer, score per category or overall, verdict, open findings with stable ids, head commit or artifact revision). Keep it in the effort's `## Review Ledger` or materials folder, never only in a scratch directory, and copy the summary table into the pull request body.
- **Fix lanes**: group findings by owner and fix them between rounds; record which findings each fix closes.
- **Stop rule**: stop when every reviewer reaches the agreed target, or at a **plateau**: the round's mean gain is below the agreed threshold (for example 0.15 on a 10-point scale) or the round limit is reached.
- **Judge at the plateau**: one reviewer not in the panel reads the open findings and decides which are worth another round; the rest are reported as declined with the reason.
- **Evidence for people**: for visual work, show before and after captures of the same states each round.

Unscored planning rounds use the same ledger without scores.
