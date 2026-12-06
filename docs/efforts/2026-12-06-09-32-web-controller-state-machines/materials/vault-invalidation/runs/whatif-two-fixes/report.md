# VaultInvalidation

TLC reached 300 states and 1253 steps. The chart draws 10 states and 17 arrows.
The chart does not draw 606 steps that stay in one chart state.
The step the app unmounts the bridge changes Stream, Index and Graph, or Stream and Graph, or Stream and Index, at the same time.
The step the stream reopens [refresh all] changes Stream and Graph, or Stream, Index and Graph, or Stream and Index, at the same time.
The step an index event arrives changes Index and Graph at the same time.
The step the 750 ms window closes [refetch] changes Index and Graph at the same time.

## NoRedundantGraphRefresh breaks
The shortest path has 12 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the stream opens [no refresh]: Stream Stream open, Index No window, Graph Graph idle
2. the server changes the index: Stream Stream open, Index No window, Graph Graph idle
3. an index event arrives: Stream Stream open, Index Window open, Graph Graph refresh due
4. the 750 ms window closes: Stream Stream open, Index No window, Graph Graph refresh due
5. the server changes the index: Stream Stream open, Index No window, Graph Graph refresh due
6. an index event arrives: Stream Stream open, Index Window open, Graph Graph refresh due
7. the server changes the index: Stream Stream open, Index Window open, Graph Graph refresh due
8. an index event arrives: Stream Stream open, Index Window, refetch pending, Graph Graph refresh due
9. the 5 s graph timer fires: Stream Stream open, Index Window, refetch pending, Graph Graph idle
10. the 750 ms window closes [refetch]: Stream Stream open, Index Window open, Graph Graph refresh due
11. the 750 ms window closes: Stream Stream open, Index No window, Graph Graph refresh due
12. the 5 s graph timer fires: Stream Stream open, Index No window, Graph Graph idle

## Rules that hold
TypeOK, IndexEventNeverDropped, IndexChangeReachesQueries, ValidationChangeReachesQueries, GraphChangeReachesGraph, GraphTimerRunsWhileBehind, OutageEndsInFullRefresh, NoRedundantIndexRefetch, UnmountLeavesNoTimer, NoDeadlock
