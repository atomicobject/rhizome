# VaultInvalidation

TLC reached 333 states and 1379 steps. The chart draws 14 states and 32 arrows.
The chart does not draw 400 steps that stay in one chart state.
The step the app unmounts the bridge changes Stream, Index and Graph, or Stream and Graph, or Stream and Index, at the same time.
The step the stream reopens [refresh all] changes Stream and Graph at the same time.
The step an index event arrives changes Stream, Index and Graph, or Stream and Index, at the same time.
The step the 750 ms window closes [refetch] changes Index and Graph at the same time.

## IndexChangeEventuallyRefetched breaks
TLC's counterexample is in tlc-IndexChangeEventuallyRefetched.out. It has 6 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the connection drops: Stream Reconnecting (never opened), Index No window, Graph Graph idle
2. the server changes the index: Stream Reconnecting (never opened), Index No window, Graph Graph idle
3. the stream opens [no refresh]: Stream Stream open, Index No window, Graph Graph idle
4. the server changes validation: Stream Stream open, validation event in flight, Index No window, Graph Graph idle
5. a validation event arrives: Stream Stream open, Index No window, Graph Graph idle
6. the server changes validation: Stream Stream open, validation event in flight, Index No window, Graph Graph idle
The run loops through "Stream Stream open, validation event in flight, Index No window, Graph Graph idle" and "Stream Stream open, Index No window, Graph Graph idle" forever.

## GraphChangeEventuallyRefreshed breaks
TLC's counterexample is in tlc-GraphChangeEventuallyRefreshed.out. It has 6 steps:
0. Stream First connect, Index No window, Graph Graph idle
1. the connection drops: Stream Reconnecting (never opened), Index No window, Graph Graph idle
2. the server changes the index: Stream Reconnecting (never opened), Index No window, Graph Graph idle
3. the stream opens [no refresh]: Stream Stream open, Index No window, Graph Graph idle
4. the server changes validation: Stream Stream open, validation event in flight, Index No window, Graph Graph idle
5. a validation event arrives: Stream Stream open, Index No window, Graph Graph idle
6. the server changes validation: Stream Stream open, validation event in flight, Index No window, Graph Graph idle
The run loops through "Stream Stream open, validation event in flight, Index No window, Graph Graph idle" and "Stream Stream open, Index No window, Graph Graph idle" forever.

## Rules that hold
TypeOK, NoDeadlock
