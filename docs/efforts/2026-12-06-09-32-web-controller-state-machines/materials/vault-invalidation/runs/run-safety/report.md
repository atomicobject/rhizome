# VaultInvalidation

TLC reached 333 states and 1379 steps. The chart draws 10 states and 17 arrows.
The chart does not draw 668 steps that stay in one chart state.
The step the app unmounts the bridge changes Stream, Index and Graph, or Stream and Graph, or Stream and Index, at the same time.
The step the stream reopens [refresh all] changes Stream and Graph at the same time.
The step an index event arrives changes Index and Graph at the same time.
The step the 750 ms window closes [refetch] changes Index and Graph at the same time.

## IndexChangeReachesQueries breaks
The shortest path has 2 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the connection drops: Stream Stream down, never opened, Index No window, Graph Graph idle
2. the server changes the index: Stream Stream down, never opened, Index No window, Graph Graph idle

## GraphChangeReachesGraph breaks
The shortest path has 2 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the connection drops: Stream Stream down, never opened, Index No window, Graph Graph idle
2. the server changes the index: Stream Stream down, never opened, Index No window, Graph Graph idle

## ValidationChangeReachesQueries breaks
The shortest path has 2 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the connection drops: Stream Stream down, never opened, Index No window, Graph Graph idle
2. the server changes validation: Stream Stream down, never opened, Index No window, Graph Graph idle

## OutageEndsInFullRefresh breaks
The shortest path has 2 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the connection drops: Stream Stream down, never opened, Index No window, Graph Graph idle
2. the stream opens [no refresh]: Stream Stream open, Index No window, Graph Graph idle

## NoRedundantIndexRefetch breaks
The shortest path has 8 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the stream opens [no refresh]: Stream Stream open, Index No window, Graph Graph idle
2. the server changes the index: Stream Stream open, Index No window, Graph Graph idle
3. an index event arrives: Stream Stream open, Index Window open, Graph Graph refresh due
4. the server changes the index: Stream Stream open, Index Window open, Graph Graph refresh due
5. an index event arrives: Stream Stream open, Index Window, refetch pending, Graph Graph refresh due
6. the connection drops: Stream Stream down, Index Window, refetch pending, Graph Graph refresh due
7. the stream reopens [refresh all]: Stream Stream open, Index Window, refetch pending, Graph Graph idle
8. the 750 ms window closes [refetch]: Stream Stream open, Index Window open, Graph Graph refresh due

## NoRedundantGraphRefresh breaks
The shortest path has 10 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the stream opens [no refresh]: Stream Stream open, Index No window, Graph Graph idle
2. the server changes the index: Stream Stream open, Index No window, Graph Graph idle
3. an index event arrives: Stream Stream open, Index Window open, Graph Graph refresh due
4. the server changes the index: Stream Stream open, Index Window open, Graph Graph refresh due
5. an index event arrives: Stream Stream open, Index Window, refetch pending, Graph Graph refresh due
6. the connection drops: Stream Stream down, Index Window, refetch pending, Graph Graph refresh due
7. the stream reopens [refresh all]: Stream Stream open, Index Window, refetch pending, Graph Graph idle
8. the 750 ms window closes [refetch]: Stream Stream open, Index Window open, Graph Graph refresh due
9. the 750 ms window closes: Stream Stream open, Index No window, Graph Graph refresh due
10. the 5 s graph timer fires: Stream Stream open, Index No window, Graph Graph idle

## Rules that hold
TypeOK, IndexEventNeverDropped, GraphTimerRunsWhileBehind, UnmountLeavesNoTimer, NoDeadlock
