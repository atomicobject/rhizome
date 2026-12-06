---------------------------- MODULE PaneStack ----------------------------
(* usePaneStack.ts driven by its one caller, NoteTab.tsx.                    *)
(* One note tab on note N with two sections S and T in the same file.        *)
(* url is the tab's fragment: "N" means no fragment, "S"/"T" a section.      *)
(* Each pane read is a request record; `cur` is TRUE while the request's     *)
(* version still equals the pane's version (paneRequestVersion), so every    *)
(* guard below is the code's own `paneRequestVersion === requestVersion` or  *)
(* `controller.signal.aborted` check.  Reads start and finish in separate    *)
(* steps, so finishes can arrive late and in any order.                      *)
(* Fixed = TRUE describes paneStackMachine.ts, which replaced that code: a   *)
(* delete keeps what the pane asked for, and one matcher follows the URL.    *)
(* Fixed also spells nodes: a node the tab shows can move to another file    *)
(* once, so it has the spelling the tab found it by (0) and its new one (1). *)
(* A pane keeps the target it was asked for, spelled 0, which a returning   *)
(* tab matches, and reads at its own spelling g: the one it last showed, or  *)
(* 1 after a move event relocated it. Once a node moved, another node can    *)
(* hold its old spelling, so the URL, which spells nodes 0, no longer finds  *)
(* the moved pane by its target.                                             *)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS MaxId,
          Nodes,             \* "N" is the tab's note; the others are its sections
          BackgroundEvents,  \* TRUE: disk changes, index retries and edit sessions run too
          UserCanRetry,      \* TRUE: the user may press the error pane's Retry button
          Fixed              \* TRUE: paneStackMachine.ts; FALSE: the code it replaced
Ids   == 1..MaxId
None  == "none"

VARIABLES stack,     \* pane ids, bottom first (paneStack)
          pane,      \* per pane id: t=requestedRef, s=resolvedRef/workspace,
                     \*   at=path#anchor, l=loading, e=error, ri=paneRequestIndexRevision,
                     \*   g=the spelling the pane reads (Fixed: Pane.node)
          inflight,  \* reads not yet settled; g is the spelling each asks for
          nextId,    \* paneSequence + 1
          url,       \* the fragment the browser URL names
          processed, \* NoteTab lastRequestedRef
          idx,       \* vault index revision
          moved      \* a node has moved to another file
vars == <<stack, pane, inflight, nextId, url, processed, idx, moved>>

Gone == [t |-> None, s |-> None, at |-> None, l |-> FALSE, e |-> "none", ri |-> 0, g |-> 0]

OnStack(p) == \E i \in 1..Len(stack) : stack[i] = p
Top == stack[Len(stack)]
Root == stack[1]

\* abortPaneRequest / the abort inside beginPaneRequest: bumps the version.
Abort(reqs, P) == {IF r.p \in P THEN [r EXCEPT !.cur = FALSE] ELSE r : r \in reqs}

\* loadPane(p, n): beginPaneRequest, then the loading patch. A refresh of the
\* node already shown keeps its content. The read asks for n at the pane's spelling.
LoadPane(pn, reqs, p, n) ==
  /\ pane' = [pn EXCEPT ![p] = [t |-> n, s |-> IF pn[p].s = n THEN n ELSE None,
                                 at |-> n, l |-> TRUE, e |-> "none", ri |-> idx, g |-> pn[p].g]]
  /\ inflight' = Abort(reqs, {p}) \cup {[p |-> p, n |-> n, g |-> pn[p].g, k |-> "read", cur |-> TRUE]}

\* setPaneStack drops panes: aborts their reads; the model forgets their fields.
Keep(n) == SubSeq(stack, 1, n)
Dropped(n) == {stack[i] : i \in (n + 1)..Len(stack)}
ForgetPanes(P) == [p \in Ids |-> IF p \in P THEN Gone ELSE pane[p]]

\* A pane's own reload target: pane.resolvedRef || pane.requestedRef.
Own(p) == IF pane[p].s # None THEN pane[p].s ELSE pane[p].t

\* A pane that can still re-read its node. In the old code only a deleted pane
\* lost its target, so this is the same set the old `t # None` guards named.
Live(p) == OnStack(p) /\ pane[p].e # "deleted"

-----------------------------------------------------------------------------
Init ==
  \* NoteTab's activation effect already ran openRootPane(tab.path).
  /\ stack = <<1>>
  /\ pane = [p \in Ids |-> IF p = 1 THEN [Gone EXCEPT !.t = "N", !.at = "N", !.l = TRUE]
                                    ELSE Gone]
  /\ inflight = {[p |-> 1, n |-> "N", g |-> 0, k |-> "read", cur |-> TRUE]}
  /\ nextId = 2
  /\ url \in Nodes
  /\ processed = None
  /\ idx = 0
  /\ moved = FALSE

\* The user follows a section link, presses Back/Forward, or clears the fragment.
UrlChanges ==
  /\ \E u \in Nodes \ {url} : url' = u
  /\ UNCHANGED <<stack, pane, inflight, nextId, processed, idx, moved>>

\* NoteTab's stack-sync effect. Waits for the root workspace.
\* Fixed: the machine's matcher (servingPane), the pane's node or, until the
\* node moves, its target. It goes back to a pane on the stack at once; only a
\* push waits for the root. The URL spells its node 0, so a moved pane (g = 1)
\* matches by neither. Without Fixed, g is always 0.
NoteTabMatch(p) == pane[p].g = 0 /\ (pane[p].t = url \/ pane[p].s = url)
\* focusOrPushNodeFromIndex's string matcher: paneNodeKey = path#anchor.
HookMatch(p) == pane[p].at = url

\* A pane on the stack already serves the URL: one the matcher finds, or the
\* root under drilled panes when the URL names the bare note.
UrlOnStack ==
  IF url = "N" THEN Len(stack) > 1 ELSE \E i \in 1..Len(stack) : NoteTabMatch(stack[i])

SyncToUrl ==
  /\ pane[Root].s # None \/ (Fixed /\ UrlOnStack)
  /\ processed # url
  /\ processed' = url
  /\ LET tabHits == {i \in 1..Len(stack) : NoteTabMatch(stack[i])}
         hookHits == {i \in 1..Len(stack) : HookMatch(stack[i])}
         Min(S) == CHOOSE i \in S : \A j \in S : i <= j
         Cut(n) == /\ stack' = Keep(n)
                   /\ pane' = ForgetPanes(Dropped(n))
                   /\ inflight' = Abort(inflight, Dropped(n))
                   /\ UNCHANGED nextId
     IN IF url = "N" THEN Cut(1)                          \* closePaneAt(1)
        ELSE IF tabHits # {} THEN Cut(Min(tabHits))       \* closePaneAt(existing + 1)
        ELSE IF ~Fixed /\ hookHits # {} THEN              \* focusOrPush finds it: {pushed: false}
               UNCHANGED <<stack, pane, inflight, nextId>>
        ELSE /\ nextId <= MaxId                           \* push and load a new pane
             /\ stack' = Append(stack, nextId)
             /\ nextId' = nextId + 1
             /\ LoadPane(pane, inflight, nextId, url)
  /\ UNCHANGED <<idx, url, moved>>

\* A read settles. Stale reads (cur = FALSE) change nothing.
ReadSucceeds ==
  \E r \in inflight :
    /\ inflight' = inflight \ {r}
    /\ pane' = IF r.cur
                 THEN [pane EXCEPT ![r.p] = [@ EXCEPT !.t = IF r.k = "read" THEN r.n ELSE @,
                                                      !.s = r.n, !.at = r.n, !.g = r.g,
                                                      !.l = FALSE, !.e = "none"]]
                 ELSE pane
    /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

ReadFails ==
  \E r \in inflight :
    /\ inflight' = inflight \ {r}
    /\ pane' = IF ~r.cur THEN pane
               ELSE IF r.k = "read"
                 THEN [pane EXCEPT ![r.p] = [@ EXCEPT !.t = r.n, !.at = r.n,
                                                      !.s = IF @ = r.n THEN @ ELSE None,
                                                      !.l = FALSE, !.e = "failed"]]
                 ELSE [pane EXCEPT ![r.p] = [@ EXCEPT !.l = FALSE, !.e = "failed"]]
    /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

\* The note file changes on disk: a vault node.changed or a subscribed
\* node.changed makes one pane re-read its own node.
NoteChangesOnDisk ==
  /\ BackgroundEvents
  /\ \E p \in Ids : Live(p) /\ LoadPane(pane, inflight, p, Own(p))
  /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

\* Fixed: node.changed with a canonical ref says the node a pane shows moved to
\* another file. The pane reads it there from now on and keeps its target.
\* Only the fixed machine spells nodes; the old configs reproduce its own bugs.
NodeMoves ==
  /\ Fixed /\ BackgroundEvents /\ ~moved
  /\ \E p \in Ids :
       /\ OnStack(p) /\ pane[p].s # None
       /\ pane' = [pane EXCEPT ![p] = [@ EXCEPT !.g = 1, !.s = None,
                                                !.l = TRUE, !.e = "none", !.ri = idx]]
       /\ inflight' = Abort(inflight, {p})
                      \cup {[p |-> p, n |-> pane[p].s, g |-> 1, k |-> "read", cur |-> TRUE]}
  /\ moved' = TRUE
  /\ UNCHANGED <<stack, nextId, url, processed, idx>>

\* node.deleted for a pane's resolved ref. The old code cleared what the pane
\* asked for but kept path#anchor; Fixed keeps the target with the deleted view.
NodeDeleted ==
  /\ \E p \in Ids :
       /\ OnStack(p) /\ pane[p].s # None
       /\ pane' = [pane EXCEPT ![p] = [@ EXCEPT !.t = IF Fixed THEN @ ELSE None, !.s = None,
                                                !.l = FALSE, !.e = "deleted"]]
       /\ inflight' = Abort(inflight, {p})
  /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

\* The vault index advances once; the effect retries failed panes whose read began earlier.
IndexAdvances ==
  /\ BackgroundEvents
  /\ idx = 0 /\ idx' = 1
  /\ UNCHANGED <<stack, pane, inflight, nextId, url, processed, moved>>

IndexRetries ==
  /\ BackgroundEvents
  /\ \E p \in Ids :
       /\ OnStack(p) /\ pane[p].e = "failed" /\ ~pane[p].l /\ pane[p].t # None
       /\ pane[p].ri < idx
       /\ LoadPane(pane, inflight, p, Own(p))
  /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

\* The edit session changes (stage, save, discard). It touches some panes; those
\* whose shown node has a returned workspace take it, the rest re-read. The
\* session returns workspaces spelled 0.
SessionChanges ==
  BackgroundEvents /\
  \E P \in SUBSET {p \in Ids : Live(p)}, W \in SUBSET Nodes :
    LET sat == {p \in P : pane[p].s \in W /\ pane[p].g = 0}
        rest == P \ sat
    IN /\ P # {}
       /\ inflight' = Abort(inflight, P)
                      \cup {[p |-> p, n |-> Own(p), g |-> pane[p].g, k |-> "reread", cur |-> TRUE]
                              : p \in rest}
       /\ pane' = [p \in Ids |->
                     IF p \in sat THEN [pane[p] EXCEPT !.at = pane[p].s, !.l = FALSE, !.e = "none"]
                     ELSE IF p \in rest THEN [pane[p] EXCEPT !.ri = idx]
                     ELSE pane[p]]
       /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

\* The Retry button on the top pane (shown when not loading, errored, no content).
\* NoteTab: loadPane(current.id, current.resolvedRef || current.requestedRef || tab.path).
\* Fixed: retryPressed reloads the pane's own node at the spelling it last
\* showed; a pane never loses its target, so the tab.path fallback never runs.
UserRetries ==
  /\ UserCanRetry
  /\ ~pane[Top].l /\ pane[Top].e # "none" /\ pane[Top].s = None
  /\ LoadPane(pane, inflight, Top, IF pane[Top].t # None THEN pane[Top].t ELSE "N")
  /\ UNCHANGED <<stack, nextId, url, processed, idx, moved>>

Next == UrlChanges \/ SyncToUrl \/ ReadSucceeds \/ ReadFails \/ NodeDeleted \/ UserRetries
        \/ NoteChangesOnDisk \/ IndexAdvances \/ IndexRetries \/ SessionChanges \/ NodeMoves

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
\* Rules, in the code's own terms.
OnStackIds == {stack[i] : i \in 1..Len(stack)}

\* The tab always has a root pane, and it always asks for the tab's note.
RootIsTheNote == Len(stack) >= 1 /\ pane[Root].t \in {"N", None}

\* A pane shows content only for the node it currently asks for.
ShowsOwnTarget == \A p \in OnStackIds : pane[p].s \in {None, pane[p].t}

\* A deleted pane shows nothing, has no spinner and no live read.
DeletedStaysCleared ==
  \A p \in OnStackIds : pane[p].e = "deleted" =>
    /\ pane[p].s = None /\ ~pane[p].l
    /\ ~\E r \in inflight : r.p = p /\ r.cur

\* A spinner always has a live read that can still settle it.
SpinnerHasOwner ==
  \A p \in OnStackIds : pane[p].l => \E r \in inflight : r.p = p /\ r.cur

\* A pane never shows a spinner and an error together.
SpinnerXorError == \A p \in OnStackIds : ~(pane[p].l /\ pane[p].e # "none")

\* Closing a pane cancels its read: every live read belongs to a pane on the stack.
NoOrphanReads == \A r \in inflight : r.cur => r.p \in OnStackIds

\* Once the tab has caught up with the URL, the top pane asks for the node the
\* URL names, or is that node's deleted placeholder.
TopMatchesUrl ==
  processed = url => (pane[Top].t = url \/ pane[Top].e = "deleted")

\* The tab can always go back to a pane it has; only a new pane waits for the
\* root's content.
FollowsUrlOnStack == (processed # url /\ UrlOnStack) => ENABLED SyncToUrl

\* Every live read asks for its pane's node at the spelling the pane reads:
\* the one it last showed, or where a move took it. Retry never falls back to
\* the spelling the pane was first asked for.
ReadsShownSpelling == \A r \in inflight : r.cur => r.g = pane[r.p].g

\* No node appears twice on the stack. A moved pane and a pane at its old
\* spelling read different nodes, so a pane's place is its target and spelling.
NoDuplicatePanes ==
  \A i, j \in 1..Len(stack) :
    i < j => (<<pane[stack[i]].t, pane[stack[i]].g>> # <<pane[stack[j]].t, pane[stack[j]].g>>
              \/ pane[stack[i]].t = None)

\* Following the URL shows a pane at the spelling the URL names, never a moved
\* pane whose target merely used to name it. The bare note is always the root.
FollowsCurrentNode ==
  [][processed' # processed /\ url # "N" => pane'[stack'[Len(stack')]].g = 0]_vars

Bound == Cardinality(inflight) <= 3
\* Chart-only bound: one read in flight at a time.
OneReadAtATime == Cardinality(inflight) <= 1
=============================================================================
