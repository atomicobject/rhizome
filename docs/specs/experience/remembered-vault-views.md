---
type: ExperienceSpec
id: SPEC-0147
aliases: [SPEC-0147, Remembered vault views]
summary: "Rhizome Desktop remembers, per repository worktree, the page and open tabs a window last left there, and restores them when any window returns, including after a relaunch, with no setting."
spec-status: active
last-updated: 2026-12-13
---

# Remembered vault views

## Summary

[[rhizome-desktop|SPEC-0113]] restores each window's layout and selection after a restart, and the desktop app already restores a window's page and open tabs after quit, stash, or the last window closing. Switching a window to another worktree, deselecting it, or closing one of several windows throws that view away. Coming back to a vault then lands on its default page with no tabs, so a person who moves between vaults rebuilds their place every time.

This spec makes the desktop app remember the view each repository worktree was last left with and bring it back when a window returns there. A view is the relative page the content shows, which sets the sidebar selection and the active tab, and the allowlisted session storage the page reports, which holds the ordered tabs. The app remembers views automatically and locally; there is no setting. It amends SPEC-0113's Windows and navigation requirements.

## Goals

- Returning to a vault in any window shows the sidebar selection, the ordered tabs, and the active tab it was last left with.
- The remembered view survives relaunching the app.
- Opening a vault that another window is showing starts from that window's current view, and the two windows then change independently.
- Window size and position stay per window, and restoring windows after quit, stash, or the last close stays exact.

## Non-Goals

- A setting to turn remembering off, or a command to forget a vault's view.
- Synchronizing a view between windows that show the same vault.
- Remembering views in the browser UI outside Rhizome Desktop.
- Remembering scroll positions, selections, or any session storage outside the existing allowlist.

## User Stories

### US1 - Return to the view I left in a vault

- id:: ^SPEC-0147-US1
- summary:: When a window comes back to a repository worktree, it shows the page and tabs that worktree was last left with, even after a relaunch.
- status:: ready

#### Acceptance Criteria

- Switching a window from worktree A to worktree B and back to A shows A's last page and A's open tabs in their order, with the same tab active.
- Deselecting a worktree and selecting it again restores its view the same way.
- Closing a window that shows A records A's view while other windows stay open. A window that later selects A, in this launch or after relaunching the app, shows that view.
- A worktree no window has left yet opens on its default page with no restored tabs.
- A remembered page that no longer exists opens whatever the runtime shows for that address, and the window keeps working.
  verification:: `desktop/src-tauri/src/sessions_tests.rs` (returning, deselecting, closing beside other windows, relaunch).

### US2 - Open a vault in a second window from its current view

- id:: ^SPEC-0147-US2
- summary:: A window that opens a worktree another window is showing starts from a copy of that window's current view and then goes its own way.
- status:: ready

#### Acceptance Criteria

- When window 1 shows worktree A and window 2 selects A, window 2 opens on window 1's current page and tabs, even if A's remembered view is older.
- Changing tabs or pages in either window afterward does not change the other.
- Window 2 keeps its own size and position.
- Windows restored after quit, Quit Rhizome, or the last window closing each show their own saved view, not another window's or the remembered one.
  verification:: `desktop/src-tauri/src/sessions_tests.rs` (second window copy and quit, stash, and last-close restore).

## Requirements

- R1. The desktop native session MUST keep remembered views keyed by repository and worktree together. Each holds only a sanitized relative page and allowlisted session storage entries, the same fields a window's session holds, and never geometry.
- R2. The app MUST record a window's view whenever the window leaves a worktree: switching to another repository or worktree, deselecting the worktree, or closing the window, whether or not other windows remain open. The most recent departure wins.
- R3. A window that selects a worktree MUST take, in order, the current view of another open window showing that worktree, the remembered view, or no view. It MUST copy the view once and MUST NOT follow later changes in the other window.
- R4. Restoring a window from quit, Quit Rhizome, a launch that kept the session, or the last window closed MUST keep that window's own saved page and session storage. Re-selecting the worktree a window already shows MUST NOT change its view.
- R5. Remembered views MUST persist in `session.json` across relaunches. The app MUST keep only the most recently left worktrees, at most 32, so the session file stays small. A malformed or older-format value MUST read as no remembered views and MUST NOT lose saved windows.
- R6. Pages and session storage MUST pass the existing checks on use: the page is joined only to the verified runtime origin and session storage is filtered to the allowlist and size limit before it reaches the page.

## Documentation plan

- `desktop/CONTEXT.md` Window session and page reports, and `desktop/README.md` Operation, describe remembered views.
- [[rhizome-desktop|SPEC-0113]] Windows and navigation carries an amendment line pointing here.
