# PaneStack

TLC reached 72 states and 221 steps. The chart draws 11 states and 22 arrows.
The chart does not draw 145 steps that stay in one chart state.

## TopMatchesUrl breaks
The shortest path has 5 steps:
0. Note (loading or failed)
1. the read returns: Note
2. the tab opens #S from the URL: Note › #S (loading or failed)
3. the read returns: Note › #S
4. the node is deleted on disk: Note › deleted
5. you press Retry: Note › Note again (loading or failed)

## NoDuplicatePanes breaks
The shortest path has 5 steps:
0. Note (loading or failed)
1. the read returns: Note
2. the tab opens #S from the URL: Note › #S (loading or failed)
3. the read returns: Note › #S
4. the node is deleted on disk: Note › deleted
5. you press Retry: Note › Note again (loading or failed)

## Rules that hold
RootIsTheNote, ShowsOwnTarget, DeletedStaysCleared, SpinnerHasOwner, SpinnerXorError, NoOrphanReads, NoDeadlock
