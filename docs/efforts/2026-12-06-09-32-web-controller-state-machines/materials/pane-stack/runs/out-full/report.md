# PaneStack

TLC reached more states than the chart budget of 500, so the chart draws only the bug paths: 6 states and 5 arrows.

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

## Rules not checked
RootIsTheNote, ShowsOwnTarget, DeletedStaysCleared, SpinnerHasOwner, SpinnerXorError, NoOrphanReads, NoDeadlock
After the first break, each TLC run stops at 100,000 distinct states. A run reached that bound before it checked these rules in every state.
