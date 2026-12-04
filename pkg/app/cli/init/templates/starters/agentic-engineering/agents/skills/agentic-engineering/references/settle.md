# Settle

Deliverable: after a merge, the records say what landed. Do this on a branch and pull request under `docs/engineering/release.md`, unless that policy allows direct commits to records.

- **Stories.** `rzm agentic-engineering settle` lists stories frozen into a complete effort on the default branch that are still `draft` or `ready`, with the effort behind each and its pull requests: recorded in the effort, named in Actual Delivered, or the one whose commit closed it (`prSource`), and `unknown` when none says. Confirm with the user that each listed story's whole scope shipped, then apply with `--dry-run false --plan <plan>`; narrow with `--stories` or `--effort` when only some are accepted. A story frozen only as a plain-text id (`evidence: text`) is listed but flipped only when `--stories` names it, after you confirm it against the effort; a frozen story range or a duplicated frozen section appears in `notes` and is never read. A story that shipped only in part keeps its status, with a note in the effort.
- **Owed checks.** List them with `query-recipe run --id open-action-items-in-folder --input folder=docs/efforts/`; the bold label that starts an item is its kind. When the assignee reports one done, check its box only (completion toggles the checkbox token) and add the outcome on its continuation line. A failed check becomes a bug or a follow-up effort.
- **Landed, still open.** An effort on the default branch that is still `planned` or `active` was merged without closure: take `close` for it on a new branch, labelling the closure as after the merge.
- **Drift.** `rzm agentic-engineering drift` lists where authored state disagrees with what Git shows; fix each row through the route it names.

Decision boundaries: settling records an outcome the human has accepted; it never decides one. Ask before flipping a story whose delivery you cannot trace to a merged effort.
