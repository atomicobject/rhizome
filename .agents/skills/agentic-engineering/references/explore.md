# Explore

Deliverable: a chosen direction, recorded as a decision, ready for `specify`. Use this route when the shape of the answer is still open: competing UI concepts, a spike, an audit before fixes, or a measurement before tuning.

- Build disposable concepts or measurements, not production code. Keep them in a materials folder named for the effort that will follow, `docs/efforts/<local-stamp>-<slug>/materials/` (HTML, images, data), so they become that effort's sibling materials once a direction is chosen. Open no effort while exploring.
- Compare concepts with scored rounds (`references/scored-rounds.md`) when judgment is contested or the user asked for a council; otherwise show the concepts side by side and recommend one.
- **Audit, then fix.** Record findings with stable ids in the materials folder, triage them with the user (fix, defer, decline), and turn the accepted set into a spec revision or an effort. A finding that contradicts an accepted decision goes back through `decide`, not straight to a fix.
- **Measure, then change.** Record the workload and the baseline measurement before changing code, and the same measurement after. Stop when the agreed target is met or the next gain is not worth its cost.

Decision boundaries: choosing a direction is the human's call. Present the options with one recommendation, record the choice with `decide`, then continue to `specify` and `effort`.
