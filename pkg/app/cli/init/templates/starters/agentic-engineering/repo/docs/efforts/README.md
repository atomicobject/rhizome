---
summary: "Hub for bounded execution records in the Agentic Engineering workflow."
---

# Efforts

An effort records delivery against frozen scope: the exact specs and stories one slice delivers, its plan and approval, what actually shipped, and the checks a person still owes. [Review and approval policy](../engineering/review-and-approval.md) decides when work needs an effort; a clear local fix does not.

## Create

Run `rzm agentic-engineering effort-new`, read the preview, then apply it with `--dry-run false --plan <plan>`. It allocates the identifier, names the file `<local timestamp>-<slug>.md`, fills `templates/effort.md.template`, and freezes the specs and stories you name. Keep the identifier and aliases stable afterwards.

## Sections

Scope, Plan, and Status are required. The template includes the rest; optional sections may stay empty or be removed.

| Section | Holds |
| --- | --- |
| Scope | The outcome, boundaries, and exclusions |
| Spec Set (Frozen) | Exact governing spec links and revisions, matching `governing-specs` |
| Stories In Scope (Frozen) | The selected story and criterion links |
| Plan | Gaps, delivery batches with exit evidence, tests, documentation, validation |
| Plan Approval (optional) | The approver's name and words, the date, and the plan revision; added only when a person approves |
| Decisions (optional) | Decisions made during the effort |
| Review Ledger (optional) | One row per review round |
| Actual Delivered | Verified outcomes, including partial ones |
| Deviations | Differences from the frozen scope and plan, with their authority |
| Owed Checks (optional) | Checks only a person can do, as assigned action items |
| Closure Checklist | Closure conditions; an unchecked item needs a carry-forward reason |
| Status | The current state, next item, and blocker |
| Execution Notes | Append-only entries with UTC timestamps |

## Lifecycle

An effort starts `planned`, becomes `active` when work starts, and is closed `complete` on its branch with `rzm agentic-engineering effort-close` before its pull request opens, so the closure lands with the work. After the merge, `rzm agentic-engineering settle` marks delivered stories satisfied, and owed checks stay open until their assignees report them done. `archived` marks an effort that was abandoned. Complete and archived efforts are historical record; new work against what they delivered gets a new effort.

## Older forms

Efforts written with earlier sections (Spec Coverage Checklist, Original Intended Delivery, Compounding Follow-ups) stay valid, as do HTML `EffortWorkspace` folders, which are read through their linked work log. The workspace templates remain in `templates/workspace/` for teams that use them; new efforts use the Markdown template.
