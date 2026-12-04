---
summary: "Hub for decision logs: decisions that no single spec or effort owns."
---

# Decisions

Most decisions belong where they govern: in the `## Decisions` section of the spec whose contract they shape, or of the effort whose plan they settle. A decision log in this folder holds the ones that cut across specs, such as a convention, a platform choice, or a policy for how the team works.

Each log is a Markdown note with a `summary` and a `## Decisions` section. Record each decision as one list item, with continuation lines for `status::` (`proposed`, `accepted`, or `superseded`), `decided::`, `by::`, `question::`, `why::`, and `supersedes::` when known. `rzm agentic-engineering decision-record` appends one and marks the decision it replaces as superseded.

Only a person accepts a decision. An open question is recorded as `proposed` with a recommendation and stays that way until its owner answers it. See [Review and approval policy](../engineering/review-and-approval.md) for who decides what.
