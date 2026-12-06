# NoteTabs

TLC reached 315 states and 3175 steps. The chart draws 7 states and 15 arrows.
The chart does not draw 2569 steps that stay in one chart state.

## LoadKeepsOpenNote breaks
The shortest path has 2 steps:
0. Vault loading, no tab command yet
1. Back or a link goes to Home: Vault loading, no tab command yet
2. the vault name arrives: Loaded, the note tab you had open is gone

## LoadKeepsOpenPage breaks
The shortest path has 2 steps:
0. Vault loading, no tab command yet
1. Back or a link goes to the note: Vault loading, no tab command yet
2. the vault name arrives: Loaded, the page you had open is gone

## LoadKeepsClosedPageClosed breaks
The shortest path has 4 steps:
0. Vault loading, no tab command yet
1. Back or a link goes to a view: Vault loading, no tab command yet
2. Back or a link goes to Home: Vault loading, no tab command yet
3. Back or a link goes to the note: Vault loading, no tab command yet
4. the vault name arrives: Loaded, a page you left is back

## Rules that hold
ShownTabIsOpen, HomeHasNoPage, StorageMatchesTabs, LoadKeepsClosedNoteClosed, NoDeadlock
