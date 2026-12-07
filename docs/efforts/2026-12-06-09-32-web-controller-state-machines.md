---
type: EffortNote
id: "EFF-2026-12-06-09-32"
aliases: ["EFF-2026-12-06-09-32"]
name: "Web controller state machines"
created-at: "2026-12-06T14:32:50Z"
status: complete
plan-approved-by: Drew Colthorp
summary: "Model the four ref-heavy web controllers in TLA+, extract each into a pure reducer with a thin React runner, and fix the bugs the models reproduced."
governing-specs: ["[[docs/specs/experience/schema-guided-note-editing|SPEC-0099]]","[[docs/specs/operations/node-subscriptions-and-live-update-runtime|SPEC-0020]]","[[docs/specs/experience/ontology-browser-navigation-model|SPEC-0030]]","[[docs/specs/experience/notes-workspace-shell|SPEC-0090]]"]
pull-requests: ["#217","#219","#220","#224"]
closed-at: "2026-12-07T01:44:08Z"
---

# Web controller state machines

## Scope

After a council on Effect UI (all three reviewers: keep React), Drew chose to keep React and take Effect UI's main benefit: each hard web controller becomes a pure state machine, `step(state, event) → [state, commands]`, and the React code becomes a thin runner that executes the commands. Each machine was modeled in TLA+ first, and every rule the models broke was reproduced against the real code as a failing test.

In scope, one controller per batch:

- `web/src/query/VaultInvalidationBridge.tsx` (SSE to query invalidation).
- `web/src/components/useOntologyEditSession.ts` (staged ontology edits, Save, restore, Discard).
- `web/src/components/usePaneStack.ts` with its caller `NoteTab.tsx` (drill-down panes in a note tab).
- `web/src/components/useNoteTabs.ts` (the Notes tab strip and its hydration from session storage).

Each batch fixes the bugs its model found. Out of scope: replacing React, adopting Effect, changing custom views or `/kit/v1/`, server changes, and a shared state-machine library before two runners need the same code.

## Spec Set (Frozen)

- [[docs/specs/experience/schema-guided-note-editing|SPEC-0099]] (last updated 2026-11-04)
- [[docs/specs/operations/node-subscriptions-and-live-update-runtime|SPEC-0020]] (last updated 2026-04-13)
- [[docs/specs/experience/ontology-browser-navigation-model|SPEC-0030]] (last updated 2026-09-06)
- [[docs/specs/experience/notes-workspace-shell|SPEC-0090]] (last updated 2026-11-06)

## Stories In Scope (Frozen)

- [[docs/specs/experience/schema-guided-note-editing#^SPEC-0099-US2|SPEC-0099-US2]]: Type into fields and narrative blocks immediately, move around the application, and return to the same durable draft.
- [[docs/specs/experience/schema-guided-note-editing#^SPEC-0099-US3|SPEC-0099-US3]]: Understand what Save is doing and resolve a conflict without losing the draft or leaving the editing context.
- [[docs/specs/operations/node-subscriptions-and-live-update-runtime#^SPEC-0020-US3|SPEC-0020-US3]]: See when the live-update path degraded and when the browser should resync.
- [[docs/specs/experience/ontology-browser-navigation-model#^SPEC-0030-US2|SPEC-0030-US2]]: Open related nodes in a new pane so I can keep the context stack I navigated through.
- [[docs/specs/experience/ontology-browser-navigation-model#^SPEC-0030-US3|SPEC-0030-US3]]: See each pane stay anchored on its own node when changes arrive.
- [[docs/specs/experience/notes-workspace-shell#^SPEC-0090-US2|SPEC-0090-US2]]: Open a note as one full-width tab, retaining each opened file until it is closed, with a modifier click to open beside.

## Spec Coverage Checklist

- [[docs/specs/operations/node-subscriptions-and-live-update-runtime#^SPEC-0020-US3|SPEC-0020-US3]]: the first open after a failed connection refreshes everything; a reconnect no longer leaves a redundant index or graph refetch. Batch 1.
- [[docs/specs/experience/schema-guided-note-editing#^SPEC-0099-US2|SPEC-0099-US2]] and [[docs/specs/experience/schema-guided-note-editing#^SPEC-0099-US3|SPEC-0099-US3]]: backed-up edits stay visible after a failed restore, an edit typed during Save survives a lost reply or a reload, a held Save stays retryable, and Save never reports success for an unwritten edit. Batch 2.
- [[docs/specs/experience/ontology-browser-navigation-model#^SPEC-0030-US2|SPEC-0030-US2]] and [[docs/specs/experience/ontology-browser-navigation-model#^SPEC-0030-US3|SPEC-0030-US3]]: a deleted pane keeps its own node, so Retry and Back reach it. Batch 3.
- [[docs/specs/experience/notes-workspace-shell#^SPEC-0090-US2|SPEC-0090-US2]]: tabs opened, closed or left before the vault name loads stay that way after it loads. Batch 4.

## Plan

### Current gap

The four controllers mirror state across refs, closure variables, generation counters and flags. The TLA+ models in `materials/` broke rules in all four, and 18 tests in `*.model.test.*` reproduce those breaks against the real code (marked `it.fails` until each batch fixes them).

### Contracts fixed by this plan

- Each machine is one module beside its controller, `<name>Machine.ts`, exporting `State`, `Event`, `Command`, `initialState` and a pure `step(state, event)` that returns `[state, commands]`. It imports no React, no fetch, no timers, no storage.
- The controller is the runner. It holds the one current state, turns DOM, network and timer callbacks into events, and executes commands. Runner-only handles (timers, abort controllers, promise resolvers) are the only refs left.
- `State` is a discriminated union where the models showed illegal combinations, so they cannot be written.
- Each machine gets a zero-DOM `<name>Machine.test.ts` that walks reachable states (exhaustively when finite, bounded otherwise) and checks the model's rules on every step. Each checker must fail when the original bug is reintroduced.
- The controller's public API stays as it is unless the model showed the API itself causes a bug; any change migrates every caller in the same batch.

### Batches

1. **Bridge (pattern batch).** `vaultInvalidationMachine.ts`, the bridge as runner, an `error` listener so a failure the browser retries by itself still counts, and the three fixes. Exit: the 5 bridge repros pass as plain `it`, the exhaustive checker passes and fails on each reintroduced bug, existing bridge suites pass unchanged.
2. **Ontology edit session.** Server revision becomes `known | unknown`, a failed restore becomes its own phase with the backup shown, a held Save that the server refuses is dropped, and dirty state is derived from acknowledged local revisions. Exit: the 4 repros pass, the hook's existing suites pass, the checker covers the model's rules.
3. **Pane stack and NoteTab.** A pane keeps its target after a delete, and one matcher decides whether a URL target already has a pane. Exit: the 2 repros pass, both existing pane-stack suites pass.
4. **Note tabs.** Before the vault name arrives every removal is recorded, and hydration always merges current tabs with stored ones. Exit: the 7 repros pass, the existing tab suites pass.

Batches 2–4 run as parallel lanes, each in its own worktree from the batch 1 commit, and each ships as its own pull request. Batch 1 ships first and fixes the pattern.

### Validation for every batch

`npm run typecheck`, `npm run lint`, `npx vitest run` for the whole web package, and the Playwright suites that exercise the controller (notes tabs, panes, ontology editing). Each pull request runs the `sol-loop` review and Greptile to 5/5, and merges under `full send` only when CI is green.

### Documentation

`docs/reference/subsystems/web.md` names the machine modules and the runner rule once batch 1 lands.

## Plan Approval

- plan-approved-by:: Drew Colthorp, 2026-12-06, in chat: "I like it. Let's do it. Steal the benefits." after the council recommended extracting pure state machines inside React, then, after reviewing the four models and the proposed batches: "/full-send once we're convinced we're in at least as good a spot for correctness and bug-free". Approved scope: batches 1–4 above, each pull request squash-merged under `full send` once its merge gate passes.

## Original Intended Delivery

Four controllers run as pure, model-checked state machines with thin React runners, and the 18 reproduced bugs are fixed.

## Actual Delivered

Partial delivery — three of four planned controllers extracted into pure state machines with thin React runners and merged on `main`, plus TLA+ models and reproducing model tests for all four controllers:

- **Batch 1 — Vault event bridge (PR #217, `ce3959cbe`):** `web/src/query/vaultInvalidationMachine.ts` + thin `VaultInvalidationBridge.tsx` runner, exhaustive zero-DOM checker (`vaultInvalidationMachine.test.ts`), and 3 bug fixes (5 repros passing: first open after failed connection refreshes all; reconnect cancels pending graph timer and clears redundant index refetch). Also landed TLA+ models in `materials/` and reproducing `*.model.test.*` tests for all four controllers.
- **Batch 4 — Note tabs (PR #219, `8f48e433c`):** `web/src/components/noteTabsMachine.ts` + `noteTabList.ts` + thin `useNoteTabs.ts` runner, bounded zero-DOM checker (`noteTabsMachine.test.ts`), and 2 bug-class fixes (7 repros passing: tabs opened or closed while the vault name loads survive hydration).
- **Batch 3 — Pane stack and NoteTab (PR #220, `061402da6`):** `web/src/components/paneStackMachine.ts` + thin `usePaneStack.ts` runner, bounded zero-DOM checker (`paneStackMachine.test.ts`), and 2 bug fixes (Retry and Back reach a deleted section pane).
- **Batch 2 — Ontology edit session (deferred / not merged):** Kept `web/src/components/useOntologyEditSession.ts` unchanged on `main`. Its TLA+ model (`materials/ontology-edit-session/OntologyEditSession.tla`) and four reproducing `it.fails` tests covering F1–F4 (`web/src/components/useOntologyEditSession.model.test.tsx`) remain on `main` as the baseline for a server+client protocol follow-up.

## Execution Notes

- 2026-12-06T14:10:00Z: Four Opus 5.5 xhigh delegates modeled one controller each with the statechart skill and reproduced every broken rule against the real code (18 tests). Models and reports are in `materials/`.
- 2026-12-06T14:38:29Z: Batch 1 done in the lead thread. The exhaustive checker in `vaultInvalidationMachine.test.ts` found no rule break in the new machine and fails with a named rule when each of the three original bugs is put back (checked by hand-mutating `step`). Index events now start the graph timer at event time rather than at refetch time, which is the model's fix for the redundant graph refresh.
- 2026-12-06T14:38:29Z: Decided against a shared `useMachine` hook before the lanes run. The note tabs runner derives state from the router location, which may not fit a generic runner; unify afterwards only if two runners match.
- 2026-12-06T15:14:25Z: Batch 4 done in its lane. `noteTabsMachine.ts` holds the strip, the address, and a vault that is `waiting` (with every tab that left the strip) or `loaded`; `useNoteTabs.ts` runs it. The 7 repros pass, the bounded checker in `noteTabsMachine.test.ts` (64,908 states) fails with the model's path when each bug class is put back, and TLC holds every rule on the three `Fixed` configs. Tabs opened while the vault loads now follow the restored tabs, so two `useNoteTabs.test.ts` order expectations changed.
- 2026-12-06T16:02:06Z: Batch 4 review round 2. The waiting vault counted address changes as edits, so hydration let them override storage. It now records only whether a user command changed the strip, as the old hook did: if one did, the screen's copies win, otherwise storage's do. The vault name's address applies once after the strip is rebuilt, so the URL is replaced once. The checker (129,024 states) adds `LoadKeepsWorkedStrip`, `LoadRestoresUntouchedTab` and `OneAddressWritePerStep`, plus a vault name that is known at mount or arrives with a new address, and fails on each reintroduced finding.
- 2026-12-06T16:32:30Z: Batch 4 review round 3 (S10). A search the address or a dropped vault name recreated sits at scroll 0, and once a user command set `acted` that 0 replaced the saved position. The waiting vault now records the searches the user scrolled; at load a search keeps the scroll the user gave it, else storage's for the same search. Notes and views had no such hole: the address carries their other fields, titles already fill from storage, and collections are not stored. The checker adds a searches world (4,387 states; tabs world still 129,024) with `LoadFillsPlaceholdersFromStorage` and `LoadKeepsScrollTheUserGave`, and fails on S10 put back, including via a name drop and return.
- 2026-12-06T16:55:19Z: Batch 4 review round 4 (S11, S12). Scroll events cannot tell the user from a layout clamp, and a refine kept the `scrolled` marker, so a dropped vault name let a 0 replace the saved scroll. The bar is no regression against main, so search scroll at load now copies the old hook: before the first load a user command lets the screen's copy win, scroll included; otherwise, and after any drop (a new `afterDrop` flag on the waiting vault), a search takes storage's scroll for the same search, the screen's only when storage lacks it. The `scrolled` set and `LoadKeepsScrollTheUserGave` are gone, and r3's first-load difference reverts. The searches world adds the Notes filter, Back/Forward between filters, and refining (13,309 states; tabs world still 129,024) under one rule, `LoadScrollsAsTheOldHook`, which fails with S10, the S11/S12 markers, a screen-wins-after-drop source order, or r3's first-load rule put back.
- 2026-12-06T17:10:00Z: Batch 4 review round 5 (S13–S15). A search's saved scroll now comes only from a copy of the same search, exact query and filters, under the same id; otherwise the rebuilt copy keeps the address's start. Older sessions can hold one search under two ids, and the address can give an id another query or a case change. Sol approved S11–S14 by round; S15 fixed in the lead thread with a hook test.
- 2026-12-06T15:17:45Z: Batch 3 done in its lane. `paneStackMachine.ts` owns the pane stack, URL following and read ids, `usePaneStack` is its runner, and NoteTab's sync refs are gone. A deleted pane keeps its target and one matcher decides URL, drill and refresh hits, so both repros pass. The checker walks all 29,546 reachable states and fails with a named rule when either bug, or a delete that leaves its read running, is put back. `PaneStack.tla` gained a `Fixed` switch: plain TLC checks 585,444 states on `Fixed.cfg` with every rule holding, and the old configs still break as before. Typecheck, lint, the full vitest run and 7 Playwright specs pass. `docs/reference/subsystems/web.md` does not name the new machine yet.
- 2026-12-06T16:24:27Z: Pane stack round-2 review fixes (S2, S6). A pane now keeps `target` (what the URL asked for, never changed, used for matching) apart from `node` (what it reads: the last shown ref, moved where a canonical event said). After a move the tab's own path still matches its root, Back returns to a moved section (128679924 pushed a copy there), and Retry reads the item a refresh renumbered. Three repros fail on aa5b69d98. The checker now moves N or S once and walks about 45,000 states with ReadsShownNode and RefollowKeepsStack; each reintroduced bug fails its named rule. `PaneStack.tla` gained the move and ReadsShownSpelling: plain TLC checks 3,648,126 states on `Fixed.cfg` with every rule holding, and a Retry that asks for the original spelling breaks ReadsShownSpelling in four steps. Edit sessions match a pane by its node, not the URL's spelling. A save receipt whose locator changed still cannot retarget a pane (pre-existing).
- 2026-12-06T17:10:00Z: Pane stack round-3 review fixes (S7, S8). A pane answers the URL by its target only until its node moves; after that the old locator may name another node, so the URL finds the pane by its node or reads the locator again, and a node match beats a target match. Back to a moved section now pushes a read of the old locator, as 128679924 did, instead of returning to the moved pane. `PaneState.requestedRef` follows the node once it moved, so a breadcrumb opens the destination while the move read is pending or failed, and NoteTab no longer rewrites an address to a moved item. Seven new tests fail on b9290d785. The checker gives S's old locator to another section after S moves, compares panes by where their node is now, and adds FollowsCurrentNode and CrumbOpensNode; about 106,000 states. `PaneStack.tla` matches only at spelling 0, compares duplicates by place, and adds the action property FollowsCurrentNode: Fixed.cfg checks 3,635,652 states with every rule holding, FixedNav.cfg 408, and the old matcher breaks FollowsCurrentNode in eight steps.
- 2026-12-06T17:29:44Z: Pane stack round-4 review fixes (S9, S10). A read records the target it asked for, and an answer to the pane's own target spelling says what that target names now, so it never marks the pane moved. A staged edit that gives a `#struct:` item a block id now leaves the pane found by its old locator: NoteTab moves the address to `#^id` as 128679924 did, and Back to the old locator returns to the existing pane instead of appending a copy. Move events and answers to another spelling that name another node still mark it moved (S7). Three new tests fail on 4eb05364a. The checker gives T a block id once (T reads as #^t, #t still names it) and adds AddressFollowsNode; about 130,000 states. Reverting the fix or dropping the asked target breaks AddressFollowsNode; matching the asked target with `sameNode` breaks only the S7 refresh test; keeping `moved` set after a target answer is equivalent on every reachable state. `PaneStack.tla` is unchanged because its reads never move a node; FixedNav.cfg holds at 408 states.
- 2026-12-06T18:34:02Z: Pane stack round-5 findings (S11, S12): pane identity now follows 128679924's rule. A pane's `target` is what its last direct read asked for, and its spelling is `requestedRef`. An edit-session reread or a resumed read keeps it. The URL goes back to the first pane whose requestedRef or shown ref it spells, or whose shown node a node-ref URL names, else the first whose path#anchor it is. The stack follows only a URL it has not followed yet. `Pane.node`, `moved`, `Read.target`, `relocate`, `sameNode` and `servingPane` are gone. The only differences from base are the TLA+ fixes. A deleted pane keeps its requestedRef and the ref it last showed, so Retry reads that ref and links and Back find the pane, while file, index and session events leave it alone. A URL that base's focusOrPush found on the stack goes back to that pane. Going back to a pane on the stack does not wait for the root's content. A throwaway differential harness ran the 128679924 hook and NoteTab URL sync beside the new ones over a fake server and compared reads, the pane stack and address writes. With the TLA+ fixes put into the old copy, 224,562 sequences (exhaustive to depth 4 plus 30,000 random walks of 30 steps, in a path tab and a node-ref tab) showed no divergence. Without the fixes, every divergence in 222,395 sequences fell into one of the four fix classes. S11, S12 and two harness-found cases are new hook tests that fail on db23dbcd2. The checker restates base's matcher (FollowsBaseRule, RequestedRefIsLastDirectRead, RereadsShownElseRequested, FollowsEachUrlOnce, a DeletedStaysCleared transition) and drops AddressFollowsNode, RefollowKeepsStack and NoDuplicatePanes. Base's rule can stack two panes for one node, so the walk expands stacks of up to three panes and checks four-pane stacks, about 320,000 states. Of 13 mutations, 10 break a named rule and 1 drops a feature from the walk. Dropping either the shown-spelling match or the path#anchor fallback passes the checker, because every ref in its world spells path#fragment, but fails the S11 test or the fallback test. `PaneStack.tla`'s fixed matcher adds HookMatch and goes back to the pane it finds. FixedNav.cfg holds at 408 states, and Fixed.cfg holds at 3,635,652 states, the same reports as round 3.
- 2026-12-06T19:54:00Z: Pane stack round-6 findings (S13, S14). The machine no longer keeps the URL: it follows only the URL NoteTab names at that moment, after every render that changes the URL or the stack, as 128679924's effect did. A root that loads in the same React batch as a link now opens only the link (S13). A read records its target, and a read React restarted asks for exactly that again, so a note whose path holds `#` keeps its structured ref (S14). Retry, file refresh, index retry and session reread already sent base's `resolvedRef || requestedRef`. As in base, a pane that never showed content still sends the locator string. The batched differential harness found three timing differences, now matched to base. First, an index-outdated failure waits for a `rendered` event after the edit session's effect, so a session reread in the same batch stands in for the retry. Second, the hook holds machine state in React state rather than useSyncExternalStore, so a settled read renders at the priority base's setState used. Third, `usePaneStack` takes NoteTab's URL and follows it after the session effect and before the index retry. Base's follow matched the stack as rendered, so a retry in the same commit that re-spelled a pane did not rename it for that follow. Retry is ignored on a pane already loading or no longer on the stack (PaneStack.tla's UserRetries and NoOrphanReads). Four model tests fail on 66f7456a7. Three of them pass on 128679924; the StrictMode `#` test fails there because base never loads under StrictMode. Two hook tests pin the Retry guards. The checker tells any URL at any step. It adds FollowsToldUrl, OnlyFollowingMovesStack, PushWaitsForRoot, ResumeRepeatsRead, RetriesAfterRender, RetriesOutdatedFailures and RenderSettles, and walks 701,538 states in about a minute. Each of 9 mutations breaks a named rule. In the harness, base's copy now takes one microtask for every failed read, as the runner does. With the TLA+ fixes in that copy, the harness ran 1,489,863 exhaustive sequences (4,382,423 steps, 2,421,422 batched) in path, node-ref and `#`-path tabs, plus 32,000 random walks of 30 steps. No divergence fell outside the TLA+ classes and two same-commit order classes. In the first order class, the same reads go out in another order. In the second, base starts an index retry for a pane its URL follow then closes, and aborts it at once. The model is unchanged, so TLC was not rerun.
- 2026-12-06T20:58:37Z: Pane stack round-7 finding (S15). Two URL commits while the root's read settled left an extra pane: `[root, #t, #u]` where 128679924 settled `[root, #u]`. The cause was microtask timing. Base awaited reads through an async `fetchPaneWorkspace` wrapper, so a read landed one microtask after the runner took it. A location commit in that microtask rendered the root still loading in base, where the URL follow waited and skipped `#t`. The runner now reads through the same wrapper. The URL follow and index retry now decide by the stack React committed, as base's effects saw it: `urlChanged` and `rendered` carry `shown`, and a push goes above the panes shown. Base's edit session, file, node and index handlers read the latest stack, so those keep the runner's; resume is runner bookkeeping. The rebuilt harness found one more timing difference. Base read the index revision with useSyncExternalStore, so an index bump rendered in a microtask, and its retry restarted a failed pane before a session reread in flight landed. The hook now reads the revision the same way. Two model tests fail on 6dd1eb21a and pass on 128679924. The checker also tells the machine a lagging rendered stack and adds PushesAboveRendered; it walks about 700,000 states in about 98 s. Deciding by the latest stack breaks FollowsBaseRule, PushWaitsForRoot, PushesAboveRendered or RetriesOutdatedFailures, depending on the decision reverted. Finding the pane by index instead of id passes, because no URL commit reaches the states where the two differ. The harness now runs a verbatim copy of 128679924's `usePaneStack.ts` beside the new hook. Both sides go through the production location store, GraphQL client with fetch faked at HTTP, node event hub and index revision. They run outside act(), one at a time, with 0 to 24 microtasks or a task between a step's actions, including URL, settle, URL. It ran 49,271 steps (21,122 batched): 2,284 exhaustive one-step sequences from three starts, 1,000 walks of 20 and 500 of 30 in a path tab, and 300 walks of 20 in each of the node-ref and `#`-path tabs. Every divergence fell into a TLA+ fix class or an accepted order class. One new order variant was found: two panes issue the same read in another order, so a settle by index answers the other pane. Eleven sequences hit a task-gap race between setTimeout and React's scheduler; a rerun of each returned equal or an accepted class. The model is unchanged, so TLC was not rerun.
- 2026-12-06T21:30:00Z: Pane stack approved by GPT-6.2 Sol after the rebuild on main's rule (S15 resolved; both request-order differences and a swapped-read variant accepted as non-behavioral). A differential harness ran a byte-identical copy of 128679924's hook beside the machine through the production location store and GraphQL client; it stays out of the repository.
- 2026-12-07T01:40:00Z: Batch 2 (`useOntologyEditSession`) dropped after 6 review rounds on `t3/ontology-edit-session-machine`. Client-only fixes for F1–F5 repeatedly introduced new data-loss, stuck-Save, or broken-read races (Sol S19–S27) because the underlying protocol lacks server-side fences/commit-op receipts. Stripping F1–F5 down to pure base parity grew production code from 866 to 1,368 LOC (+58%) and ~3,960 test LOC for zero bug fixes while still hitting parity findings (S29–S32). Drew approved closing the effort with the 3 merged PRs (#217, #219, #220), deleting the unmerged edit-session worktree/branch, and recording F1–F5 as a server+client protocol follow-up.

## Deviations

Record differences from the frozen plan and scope, with their authority.

- Pane identity follows main's rule after 5 review rounds; Drew chose 2026-12-06. The machine copies 128679924's pane matching and keeps only the TLA+-found fixes. A differential test against the old hook shows equivalence.
- Batch 2 (`useOntologyEditSession`) was dropped rather than merged; Drew Colthorp approved in chat ("yeah") on 2026-12-06. Fixing F1–F5 safely requires server protocol support (out of scope for this client-only effort), and a pure-parity extraction added ~500 prod LOC for zero bug fixes. The TLA+ model and four F1–F4 `it.fails` repros remain on `main` (`web/src/components/useOntologyEditSession.model.test.tsx`), and the full failure catalog (including prose-only findings from the dropped branch) is preserved under `## Follow-ups`.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- **Differential harness first on behavior-preserving extractions:** Both `usePaneStack` (7 rounds) and `useOntologyEditSession` (6 rounds) burned multiple review rounds discovering subtle parity regressions before building a side-by-side differential harness against the original hook. For future extractions with a no-regression constraint, run a differential harness over the real client/store boundaries on round 1 before inventing new rules.
- **Fix protocol gaps before rewriting the client state machine:** `useOntologyEditSession` showed that client-only state-machine refactors cannot safely close distributed sync races (F1–F5) when the server protocol lacks commit-op receipts or session fences. Fix the server+client contract together in a dedicated effort, then build the client machine against the clean contract.
- **Bound slow exhaustive state-walker tests in `vitest run`:** Measured on `main`, `web/src/components/paneStackMachine.test.ts` takes ~75s (1 test walking ~700k states) and `web/src/components/noteTabsMachine.test.ts` takes ~23s, versus 3ms for `vaultInvalidationMachine.test.ts`. Consider bounding or splitting deep state-space walks out of the default inner-loop `vitest run` gate if they slow down local iteration or CI.

## Follow-ups

Edit-session weaknesses for a dedicated server+client follow-up effort, separated into checks preserved on `main` versus prose-only findings recorded from the dropped Batch 2 branch (`t3/ontology-edit-session-machine`):

### Preserved checks on `main`

- **Four `it.fails` repros in `web/src/components/useOntologyEditSession.model.test.tsx` (F1–F4):**
  - F1: `shows a backed-up edit after a reload whose restore request fails`
  - F2: `can still save after a Save request never reached the server`
  - F3: `keeps an edit typed during a Save whose reply is lost`
  - F4: `writes an edit typed during a Save that a reload interrupted`
- **Preserved TLA+ rules in `materials/ontology-edit-session/OntologyEditSession.tla`:** `DiscardIsFinal`, `NewestEditShown`, `SaveWritesOnce`, `SaveAdoptedOnce`, `SaveWritesWhatYouSaw`, `NoStaleRevisionRefusal`, and `HeldSaveStaysRetryable` (a held Save refused for its revision stays held through a failed restore while edits start a new session; another tab's stage or a lost stage reply leaves the client's revision stale and rolls back the next edit).

### Prose-only findings from the dropped Batch 2 branch (not currently checked on `main`)

- **Why F1–F5 need server protocol support (Sol rounds 4–5):** Client-only fixes repeatedly opened new data-loss, stuck-Save, or broken-read paths, pointing to missing server commit receipts (committed ops/revisions), session fences, verified snapshot bases, or server-side staging reconciliation:
  - F5 (restore-time loss): a clean restore at the backup's revision hides a backed-up edit whose stage a reload cut off and deletes its backup;
  - S19: removed edit returns after reload with Save doing nothing;
  - S20: F2 retry with `replace: true` drops an acknowledged id-less alias;
  - S21: F3 recovered stage leaves later Saves stuck at rev 2 vs server rev 3;
  - S22: F4 second reload + restart loses a Save base completes;
  - S23: F4 added stage loses reply and causes next unrelated edit to roll back;
  - S24: live session ignores commit snapshot while F4 treated snapshot ops as written;
  - S25: F1 refused backup attached via `useActiveEditSession` breaks unrelated GraphQL/ontology reads;
  - S26: F5 keeps a clean restore's backup alive so another tab's no-op stage + reload + editing another field while preview is pending wipes the new edit's backup and causes `create` rev 1 to be ignored below rev 3;
  - S27: F5 attaches local edits to the clean preview with empty `baseDocuments`, which Go refuses after restart.
- **Revision 0 skips server conflict checks:** A stage or Save after the server refused a session's first edit, and a backed-up Save made before the session had a revision, can send `expectedRevision: 0`.
- **Stale-revision rollback loss:** Under stale-revision refusals, rolling back the next edit drops user changes rather than preserving them for retry.
- **Queued Save witnesses & prototype-named op IDs:** A queued Save flushes edits with witnesses from before an earlier in-flight Save landed, causing cascading commit conflicts; and `useOntologyEditSession.ts` reads `submission.boundaryRevisions[operationKey(op)]` without `Object.hasOwn`, dropping a new op named `__proto__`/`constructor`/`toString` staged during an in-flight Save.
- **Restore, restart, and multi-tab races:** Clean restore hiding local edits or letting a later Save overwrite another tab's value; reload before create reply restoring without a revision; edit typed during restore staging to a separate session; earlier page's stage/Discard landing after restore; restart leaving a held Save to rebuild an older session; another tab's rebuild dropping this page's staged edits; Changes removals dropping concurrent edits or forgotten across reload.

## Status

Closed with partial delivery (3 of 4 controllers merged in #217, #219, #220; Batch 2 `useOntologyEditSession` deferred to a server+client protocol follow-up). Frozen stories `SPEC-0020-US3`, `SPEC-0030-US2`, `SPEC-0030-US3`, `SPEC-0099-US2`, and `SPEC-0099-US3` remain `ready` because this effort targeted specific controller bugs rather than full story delivery; `SPEC-0090-US2` is already `satisfied`.
