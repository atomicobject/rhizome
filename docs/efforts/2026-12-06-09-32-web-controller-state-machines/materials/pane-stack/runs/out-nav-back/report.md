# PaneStack

TLC reached 414 states and 1551 steps. The chart draws 29 states and 84 arrows.
The chart does not draw 1073 steps that stay in one chart state.

## TopMatchesUrl breaks
The shortest path has 8 steps:
0. Note (loading or failed)
1. the read returns: Note
2. the tab opens #S from the URL: Note › #S (loading or failed)
3. the read returns: Note › #S
4. the node is deleted on disk: Note › deleted
5. you go to #T: Note › deleted
6. the tab opens #T from the URL: Note › deleted › #T (loading or failed)
7. you go to #S: Note › deleted › #T (loading or failed)
8. the tab follows the URL: Note › deleted › #T (loading or failed)

## Rules that hold
RootIsTheNote, ShowsOwnTarget, DeletedStaysCleared, SpinnerHasOwner, SpinnerXorError, NoOrphanReads, NoDuplicatePanes, NoDeadlock
