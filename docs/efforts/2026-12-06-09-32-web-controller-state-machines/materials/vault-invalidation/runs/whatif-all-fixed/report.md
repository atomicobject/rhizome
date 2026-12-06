# VaultInvalidation

TLC reached 239 states and 957 steps. The chart draws 14 states and 31 arrows.
The chart does not draw 296 steps that stay in one chart state.
The step the app unmounts the bridge changes Stream, Index and Graph, or Stream and Graph, or Stream and Index, at the same time.
The step the stream reopens [refresh all] changes Stream and Graph, or Stream, Index and Graph, or Stream and Index, at the same time.
The step an index event arrives changes Stream, Index and Graph, or Stream and Index, or Stream and Graph, at the same time.

## Rules that hold
TypeOK, IndexEventNeverDropped, IndexChangeReachesQueries, ValidationChangeReachesQueries, GraphChangeReachesGraph, GraphTimerRunsWhileBehind, OutageEndsInFullRefresh, NoRedundantIndexRefetch, NoRedundantGraphRefresh, UnmountLeavesNoTimer, NoDeadlock, IndexChangeEventuallyRefetched, GraphChangeEventuallyRefreshed
