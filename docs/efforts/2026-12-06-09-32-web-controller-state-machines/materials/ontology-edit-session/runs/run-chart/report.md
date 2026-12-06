# OntologyEditSession

TLC reached 2,710 states, more than the chart budget of 500, so the chart draws only the bug paths: 10 states and 15 arrows.

## NewestEditShown breaks
The shortest path has 7 steps:
0. Nothing staged
1. you edit: Staging an edit
2. the edit is sent: Staging an edit
3. you reload the page: Restoring after a reload
4. the restore reads the session: Restoring after a reload
5. the old page's request lands: Restoring after a reload
6. the session read never reaches the server: Restoring after a reload
7. the restore fails: Edits backed up but not shown: your newest edit is hidden

## HeldSaveStaysRetryable breaks
The shortest path has 11 steps:
0. Nothing staged
1. you edit: Staging an edit
2. the edit is sent: Staging an edit
3. the server applies the new session: Staging an edit
4. the server accepts the edit: Edits staged
5. you press Save: Saving
6. Save is sent: Saving
7. you edit: Saving
8. the Save never reaches the server: Saving
9. Save fails: Staging an edit
10. the edit is sent: Staging an edit
11. the server applies the edit: Staging an edit: the held Save can never succeed

## NoStaleRevisionRefusal breaks
The shortest path has 12 steps:
0. Nothing staged
1. you edit: Staging an edit
2. the edit is sent: Staging an edit
3. the server applies the new session: Staging an edit
4. the server accepts the edit: Edits staged
5. you press Save: Saving
6. Save is sent: Saving
7. you edit: Saving
8. the server applies the Save: Saving
9. the Save lands but its reply is lost: Saving
10. Save fails: Staging an edit
11. the edit is sent: Staging an edit
12. the server refuses the edit: stale revision: Staging an edit: an edit was refused for a stale revision

## SaveWritesWhatYouSaw breaks
The shortest path has 16 steps:
0. Nothing staged
1. you edit: Staging an edit
2. the edit is sent: Staging an edit
3. the server applies the new session: Staging an edit
4. the server accepts the edit: Edits staged
5. you press Save: Saving
6. Save is sent: Saving
7. you edit: Saving
8. you reload the page: Restoring after a reload
9. the restore resends the held Save: Restoring after a reload
10. the old page's request lands: Restoring after a reload
11. the server applies the Save: Restoring after a reload
12. the restore succeeds: Edits staged
13. you press Save: Saving
14. Save is sent: Saving
15. the server applies the Save: Saving: the held Save can never succeed
16. Save succeeds: Nothing staged: Saved without the typed edit and your newest edit is hidden

## Rules that hold
DiscardIsFinal, SaveWritesOnce, SaveAdoptedOnce, NoDeadlock
