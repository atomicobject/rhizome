# NoteTabs

TLC reached 273 states and 1971 steps. The chart draws 7 states and 13 arrows.
The chart does not draw 1627 steps that stay in one chart state.

## LoadKeepsOpenNote breaks
The shortest path has 2 steps:
0. Vault loading, no tab command yet
1. you click the Home tab: Vault loading, no tab command yet
2. the vault name arrives: Loaded, the note tab you had open is gone

## LoadKeepsOpenPage breaks
The shortest path has 2 steps:
0. Vault loading, no tab command yet
1. you open the note: Vault loading, you used a tab command
2. the vault name arrives: Loaded, the page you had open is gone

## LoadKeepsClosedPageClosed breaks
The shortest path has 4 steps:
0. Vault loading, no tab command yet
1. you open a view: Vault loading, you used a tab command
2. you click the Home tab: Vault loading, you used a tab command
3. you open the note: Vault loading, you used a tab command
4. the vault name arrives: Loaded, a page you left is back

## Rules that hold
ShownTabIsOpen, HomeHasNoPage, StorageMatchesTabs, LoadKeepsClosedNoteClosed, NoDeadlock
