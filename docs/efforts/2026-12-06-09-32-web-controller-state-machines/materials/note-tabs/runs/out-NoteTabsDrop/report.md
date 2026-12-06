# NoteTabs

TLC reached 445 states and 3683 steps. The chart draws 9 states and 27 arrows.
The chart does not draw 3058 steps that stay in one chart state.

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

## LoadKeepsClosedNoteClosed breaks
The shortest path has 4 steps:
0. Vault loading, no tab command yet
1. the vault name arrives: Loaded
2. the vault name goes away: Vault name gone after loading
3. you close a tab: Vault name gone after loading
4. the vault name comes back: Loaded, a note you closed is back

## LoadKeepsClosedPageClosed breaks
The shortest path has 4 steps:
0. Vault loading, no tab command yet
1. you open a view: Vault loading, you used a tab command
2. you click the Home tab: Vault loading, you used a tab command
3. you open the note: Vault loading, you used a tab command
4. the vault name arrives: Loaded, a page you left is back

## Rules that hold
ShownTabIsOpen, HomeHasNoPage, StorageMatchesTabs, NoDeadlock
