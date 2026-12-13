---
type: EffortNote
id: "EFF-2026-12-13-17-51"
aliases: ["EFF-2026-12-13-17-51"]
name: "Remembered vault views"
created-at: "2026-12-13T22:51:07Z"
status: active
plan-approved-by: "[[Drew Colthorp]]"
summary: "Rhizome Desktop remembers each repository worktree's last page and tabs and restores them when a window returns, including after relaunch."
governing-specs: ["[[docs/specs/experience/remembered-vault-views|SPEC-0147]]"]
---

# Remembered vault views

## Scope

Rhizome Desktop remembers, per repository and worktree, the page and allowlisted session storage a window last left there, and restores them when a window selects that worktree again, in this launch or after a relaunch. A second window that opens a worktree another window shows starts from a copy of that window's current view. Everything lives in the native window session (`desktop/src-tauri/src/sessions.rs`) and `session.json`; the shell, the runtime web UI, and the page report protocol are unchanged. Excluded: a setting, a forget command, synchronization between windows, and browser-only behavior.

## Spec Set (Frozen)

- [[docs/specs/experience/remembered-vault-views|SPEC-0147]] (last updated 2026-12-13)

## Stories In Scope (Frozen)

- [[docs/specs/experience/remembered-vault-views#^SPEC-0147-US1|SPEC-0147-US1]]: When a window comes back to a repository worktree, it shows the page and tabs that worktree was last left with, even after a relaunch.
- [[docs/specs/experience/remembered-vault-views#^SPEC-0147-US2|SPEC-0147-US2]]: A window that opens a worktree another window is showing starts from a copy of that window's current view and then goes its own way.

## Spec Coverage Checklist

- R1, R5: `RememberedView` and `Session.views` in `desktop/src-tauri/src/state.rs`; `remember` keeps the 32 most recently left worktrees. Evidence: `remembered_views_keep_only_the_most_recently_left_worktrees`, `older_and_malformed_view_fields_preserve_window_selection`.
- R2, US1: `Sessions::retarget` (switch and deselect) and `Sessions::close` record departures. Evidence: `returning_to_a_worktree_restores_the_view_it_was_left_with`, `a_window_closed_beside_others_leaves_its_view_for_the_next_launch`.
- R3, US2: `Sessions::retarget` prefers another open window's current view, then the remembered one. Evidence: `a_second_window_copies_the_current_view_and_then_goes_its_own_way`.
- R4: restoring a window assigns its saved session without retargeting, and re-selecting the same target is a no-op. Evidence: the existing quit, stash, and last-close tests in `desktop/src-tauri/src/sessions_tests.rs`, and `switching_worktrees_starts_unseen_ones_fresh_and_ignores_late_reports`.
- R6: unchanged consumers. `pipeline::show` joins the saved page through `security::join_page`, and `windows::receive_title` filters stored entries with `page::sanitize_view_state` before `Command::ViewState`.

## Plan

Current gap: `sessions.rs` cleared a window's page and session storage whenever its repository or worktree changed, and `close` discarded the view of any window that was not the last one.

1. Persist `views: Vec<RememberedView>` in `session.json`, least recent first, read leniently.
2. Replace the clearing `set_target` with `Sessions::retarget`: record the departing view, then hydrate the window from another open window showing the target, else the remembered view, else nothing. Switch (`pipeline::open`, the shell's `session` action) and deselect (`pipeline::deselect`) both route through it.
3. `Sessions::close` applies the live snapshot and records the view for every close, not only the last.
4. Load views in `Sessions::begin` and write them in `Sessions::save`.
5. Red/green regression tests in `desktop/src-tauri/src/sessions_tests.rs`; docs in `desktop/CONTEXT.md`, `desktop/README.md`, SPEC-0147, and the SPEC-0113 amendment.

Exit evidence: the new tests fail on the old clearing behavior and pass after; `make desktop-check` steps pass.

## Plan Approval

Drew approved this as a full send on 2026-12-13, relayed by the parent thread's brief: "User approved full send, automatic local remembering of vault views with NO setting." The brief fixed the single design recorded in Plan.

## Original Intended Delivery

Automatic, local remembering of vault views per repository worktree in Rhizome Desktop, restored on return and across relaunch, with independent copies for a second window and unchanged per-window geometry and quit/stash restore.

## Actual Delivered

Delivered as planned on branch `feature/remember-vault-views`. Direct app proof in the packaged app, independent review, and the pull request belong to the parent thread.

## Execution Notes

- 2026-12-13T22:48:55Z: Traced the pipeline before the red run. The shell selects through `pipeline::open`, which calls `Sessions::set_target` under the pane lock before navigation, so hydrating there gives `pipeline::show` the restored page and `windows::receive_title` the restored storage for a fresh runtime origin's `rhizome-desktop:view-state` request. A New Window starts with no target, and the shell then selects the most recent repository through the same path. Restored windows are assigned their saved session in `windows::create` and their first selection matches it, so they keep their exact view.
- 2026-12-13T22:48:55Z: Red. With `retarget` added on the old clearing semantics, `cargo test --locked sessions::` failed 4 of 16: returning, second window copy, closing beside others with relaunch, and the 32-entry limit, each restoring `(None, {})`.
- 2026-12-13T22:49:23Z: Green. The same command passed 16 of 16 after the implementation.
- 2026-12-13T22:51:26Z: Desktop gate steps, run from `desktop/`: `npm run check` (269 tests), `cargo fmt --check`, `cargo test --locked` (236 passed, 1 ignored), `cargo clippy --locked --all-targets -- -D warnings`, and `desktop/scripts/app-instances_test.sh` all passed. `npm run rzm` and `npm run build` ran first to provide the sidecar and frontend the Tauri build needs.

## Verification

Automated: the Execution Notes commands. Not run here: the packaged app with real worktrees (parent thread) and `make desktop-build`.

## Review Ledger

Self-review of the full diff by the implementing delegate. The parent thread runs the independent review and records it here.

## Owed Checks

- [ ] **Click-through**: In the packaged app, open a repository with two worktrees, open tabs in one, switch to the other and back, close one of two windows, relaunch, and open the same worktree in a second window; confirm the page, tab order, and active tab return and that window sizes stay per window. #action-item
  assignee:: [[Drew Colthorp]]

## Deviations

None.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Record recurring friction and the smallest durable improvement.

## Status

Implemented and committed on `feature/remember-vault-views`. Next: the parent thread's independent review, direct app proof, closure, and pull request.
