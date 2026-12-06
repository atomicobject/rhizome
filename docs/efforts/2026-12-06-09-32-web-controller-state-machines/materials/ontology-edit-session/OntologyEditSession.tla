---- MODULE OntologyEditSession ----
(***************************************************************************)
(* useOntologyEditSession (web/src/components/useOntologyEditSession.ts)  *)
(* against the edit-session server (pkg/app/web/ontology.go,              *)
(* ontology_sessions.go, ontology_commit_receipt.go).                     *)
(*                                                                         *)
(* One edited field. An edit value is the edit's number (1..MaxEdits); 0  *)
(* means "no staged op" in a session and "the original value" on disk.    *)
(*                                                                         *)
(* Client: every hook action runs on one promise chain (actionChainRef),  *)
(* so jobs run one at a time from `queue`. The synchronous half of        *)
(* stageOps (optimistic session, local revision) runs at call time.       *)
(* Every request is a separate send and reply so a reply can be late,     *)
(* lost after the server applied it, or never reach the server.           *)
(* A reload drops page memory, keeps localStorage and the server, and     *)
(* leaves any unsent-to-server request as an orphan that may still land.  *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets, TLC

CONSTANTS MaxEdits, MaxSaves, MaxFaults, MaxReloads, MaxRestarts, MaxDiscards

Max(a, b) == IF a > b THEN a ELSE b
Sids == 1..MaxEdits

NoPend == [has |-> FALSE, req |-> 0, exp |-> 0, sid |-> 0, snap |-> 0, srev |-> 0, bops |-> 0, brev |-> 0]
NoStore == [has |-> FALSE, sid |-> 0, ops |-> 0, rev |-> 0, pend |-> NoPend, lrev |-> 0]
NoSess == [sid |-> 0, ops |-> 0, rev |-> 0, dirty |-> FALSE]
NoSnap == [has |-> FALSE, ops |-> 0, rev |-> 0]
NoReq == [k |-> "none", sid |-> 0, req |-> 0, exp |-> 0, ops |-> 0, snap |-> NoSnap]
NoResp == [ok |-> FALSE, code |-> "none", sid |-> 0, rev |-> 0, ops |-> 0, dirty |-> FALSE, outcome |-> "none"]
NetErr == [NoResp EXCEPT !.code = "network"]
NoNet == [st |-> "none", req |-> NoReq, resp |-> NoResp]
NoSrvSess == [live |-> FALSE, rev |-> 0, ops |-> 0, rc |-> {}]

Job(kind) == [k |-> kind, step |-> "queued", create |-> FALSE, v |-> 0, sub |-> 0,
              before |-> 0, revBefore |-> 0, prevSid |-> 0, optSid |-> 0, cur |-> NoSess,
              bops |-> 0, brev |-> 0, req |-> 0, sent |-> NoPend]

\* Page memory: sessionRef (sid, vis, vrev, dirty), localOpsRef (lop),
\* localRevisionsRef (lrev), localRevisionClockRef (clock),
\* serverRevisionRef (srv), transportDirtyRef (tdirty), pendingCommitRef
\* (pend), discardsRef (discards), actionChainRef (queue).
InitClient == [sid |-> 0, vis |-> 0, vrev |-> 0, dirty |-> FALSE, lop |-> 0, lrev |-> 0,
               clock |-> 0, srv |-> 0, tdirty |-> FALSE, pend |-> NoPend, discards |-> 0,
               queue |-> << >>]

VARIABLES c,       \* page memory (lost on reload)
          st,      \* localStorage snapshot (persistSnapshot)
          s,       \* server: sessions, commit receipts on disk, vault value
          net,     \* this page's one in-flight request
          orphan,  \* a request a reloaded page left on the wire
          k,       \* counters that bound the model
          g        \* history the rules read

vars == <<c, st, s, net, orphan, k, g>>

Init ==
  /\ c = InitClient
  /\ st = NoStore
  /\ s = [sess |-> [i \in Sids |-> NoSrvSess], crc |-> {}, disk |-> 0]
  /\ net = NoNet
  /\ orphan = NoNet
  /\ k = [edit |-> 0, req |-> 0, sid |-> 0, saves |-> 0, faults |-> 0,
          reloads |-> 0, restarts |-> 0, discards |-> 0]
  /\ g = [newest |-> 0, refused |-> {}, discarded |-> {}, stale |-> FALSE,
          adoptBad |-> FALSE, writtenBy |-> {}, doubleWrite |-> FALSE,
          adopted |-> {}, adoptTwice |-> FALSE]

(***************************************************************************)
(* Client helpers, one per hook function.                                  *)
(***************************************************************************)

\* persistSnapshot: a null or clean session removes the backup.
Persist(cc) == IF cc.sid = 0 \/ ~cc.dirty THEN NoStore
               ELSE [has |-> TRUE, sid |-> cc.sid, ops |-> cc.vis, rev |-> cc.vrev,
                     pend |-> cc.pend, lrev |-> cc.lrev]

\* applySession: a null session also zeroes serverRevisionRef.
SetSession(cc, ss) == [cc EXCEPT !.sid = ss.sid, !.vis = ss.ops, !.vrev = ss.rev,
                                 !.dirty = ss.dirty, !.srv = IF ss.sid = 0 THEN 0 ELSE @]

Cur(cc) == [sid |-> cc.sid, ops |-> cc.vis, rev |-> cc.vrev, dirty |-> cc.dirty]
Snap(ss) == [has |-> TRUE, ops |-> ss.ops, rev |-> ss.rev]

\* applyServerSession. Returns the page and whether applySession ran.
ApplyServer(cc, r) ==
  IF r.rev < cc.srv THEN [c |-> cc, wrote |-> FALSE]
  ELSE [c |-> [SetSession(cc, [sid |-> r.sid,
                               ops |-> IF cc.lop # 0 /\ r.dirty THEN cc.lop ELSE r.ops,
                               rev |-> r.rev, dirty |-> r.dirty])
               EXCEPT !.srv = r.rev, !.tdirty = (cc.lop # 0 /\ r.ops # cc.lop)],
        wrote |-> TRUE]

\* acknowledgeServerSession: keep a local op newer than the submitted one,
\* adopt the server's canonical op, or drop an op the server does not hold.
Ack(cc, j, r) ==
  LET keep == cc.lop # 0 /\ cc.lrev > j.sub
      lop1 == IF cc.lop = 0 THEN 0 ELSE IF keep THEN cc.lop ELSE r.ops
      lrev1 == IF cc.lop # 0 /\ ~keep /\ r.ops = 0 THEN 0 ELSE cc.lrev
  IN ApplyServer([cc EXCEPT !.lop = lop1, !.lrev = lrev1], r)

\* The success branch of commit() and of the restore effect.
Adopt(cc, sub, r) ==
  LET brev == IF sub.bops # 0 THEN sub.brev ELSE 0
      remaining == IF cc.lop # 0 /\ cc.lrev > brev THEN cc.lop ELSE 0
      lrev1 == IF sub.bops # 0 /\ cc.lrev <= sub.brev THEN 0 ELSE cc.lrev
      c1 == [cc EXCEPT !.pend = NoPend, !.lop = remaining, !.lrev = lrev1,
                       !.srv = Max(cc.srv, r.rev)]
  IN IF remaining = 0 THEN SetSession(c1, NoSess)
     ELSE SetSession(c1, [sid |-> r.sid, ops |-> remaining, rev |-> r.rev, dirty |-> TRUE])

\* stageOps rollBack after a 4xx refusal.
RollBack(cc, j) ==
  LET sup == cc.lrev # j.sub
      restored == IF sup THEN cc.lop ELSE j.before
      lrev1 == IF sup THEN cc.lrev ELSE j.revBefore
      c1 == [cc EXCEPT !.lop = restored, !.lrev = lrev1]
  IN IF (restored = 0 /\ j.prevSid = 0) \/ cc.sid = 0 THEN SetSession(c1, NoSess)
     ELSE SetSession(c1, [sid |-> cc.sid, ops |-> restored, rev |-> cc.vrev, dirty |-> restored # 0])

NewPend(cc, com, j, req) ==
  [has |-> TRUE, req |-> req, exp |-> IF com.rev # 0 THEN com.rev ELSE cc.srv,
   sid |-> com.sid, snap |-> com.ops, srev |-> com.rev, bops |-> j.bops, brev |-> j.brev]

(***************************************************************************)
(* Server, mirroring the Go handlers. Any handler error is HTTP 400.       *)
(***************************************************************************)

\* ensureOntologyEditSession: an unknown session is rebuilt from a snapshot.
Ensure(S, r) ==
  IF S[r.sid].live THEN S
  ELSE IF r.snap.has
       THEN [S EXCEPT ![r.sid] = [live |-> TRUE, rev |-> Max(1, r.snap.rev), ops |-> r.snap.ops, rc |-> {}]]
       ELSE S

Ok(id, rev, ops, outcome) == [ok |-> TRUE, code |-> "none", sid |-> id, rev |-> rev, ops |-> ops,
                              dirty |-> ops # 0, outcome |-> outcome]
Fail(code) == [NoResp EXCEPT !.code = code]

Serve(sv, r) ==
  CASE r.k = "create" ->
         IF sv.sess[r.sid].live THEN [srv |-> sv, resp |-> Fail("exists"), wrote |-> FALSE]
         ELSE [srv |-> [sv EXCEPT !.sess[r.sid] = [live |-> TRUE, rev |-> 1, ops |-> r.ops, rc |-> {}]],
               resp |-> Ok(r.sid, 1, r.ops, "none"), wrote |-> FALSE]
    [] r.k = "stage" ->
         LET S1 == Ensure(sv.sess, r)
             e == S1[r.sid]
             hit == {x \in e.rc : x.req = r.req}
             okr == Ok(r.sid, e.rev + 1, r.ops, "none")
         IN IF r.ops = 0 THEN [srv |-> sv, resp |-> Fail("noops"), wrote |-> FALSE]
            ELSE IF ~e.live THEN [srv |-> sv, resp |-> Fail("notfound"), wrote |-> FALSE]
            ELSE IF hit # {} THEN [srv |-> [sv EXCEPT !.sess = S1],
                                   resp |-> (CHOOSE x \in hit : TRUE).resp, wrote |-> FALSE]
            ELSE IF r.exp # 0 /\ r.exp # e.rev
                 THEN [srv |-> [sv EXCEPT !.sess = S1], resp |-> Fail("revision"), wrote |-> FALSE]
            ELSE [srv |-> [sv EXCEPT !.sess = [S1 EXCEPT ![r.sid] =
                             [live |-> TRUE, rev |-> e.rev + 1, ops |-> r.ops,
                              rc |-> e.rc \cup {[req |-> r.req, resp |-> okr]}]]],
                  resp |-> okr, wrote |-> FALSE]
    [] r.k = "preview" ->
         LET S1 == Ensure(sv.sess, r) IN
         IF ~S1[r.sid].live THEN [srv |-> sv, resp |-> Fail("notfound"), wrote |-> FALSE]
         ELSE [srv |-> [sv EXCEPT !.sess = S1],
               resp |-> Ok(r.sid, S1[r.sid].rev, S1[r.sid].ops, "none"), wrote |-> FALSE]
    [] r.k = "commit" ->
         \* The server commits the ops it holds, not the client's snapshot.
         LET hit == {x \in sv.crc : x.req = r.req}
             x == CHOOSE y \in hit : TRUE
             S1 == Ensure(sv.sess, r)
             e == S1[r.sid]
             applied == e.ops # 0 /\ e.ops # sv.disk
             okr == Ok(r.sid, e.rev + 1, 0, IF applied THEN "committed" ELSE "unchanged")
         IN IF hit # {} THEN
              IF r.snap.has /\ ~(x.sid = r.sid /\ x.exp = r.exp /\ x.ops = r.snap.ops)
              THEN [srv |-> sv, resp |-> Fail("reused"), wrote |-> FALSE]
              ELSE [srv |-> sv, resp |-> x.resp, wrote |-> FALSE]
            ELSE IF ~e.live THEN [srv |-> sv, resp |-> Fail("notfound"), wrote |-> FALSE]
            ELSE IF r.exp # 0 /\ r.exp # e.rev
                 THEN [srv |-> [sv EXCEPT !.sess = S1], resp |-> Fail("revision"), wrote |-> FALSE]
            ELSE [srv |-> [sv EXCEPT !.sess = [S1 EXCEPT ![r.sid] = [e EXCEPT !.rev = @ + 1, !.ops = 0]],
                                     !.disk = IF applied THEN e.ops ELSE @,
                                     !.crc = @ \cup {[req |-> r.req, sid |-> r.sid, exp |-> r.exp,
                                                      ops |-> e.ops, resp |-> okr]}],
                  resp |-> okr, wrote |-> applied]
    [] r.k = "delete" ->
         IF sv.sess[r.sid].live
         THEN [srv |-> [sv EXCEPT !.sess[r.sid] = NoSrvSess], resp |-> Ok(r.sid, 0, 0, "none"), wrote |-> FALSE]
         ELSE [srv |-> sv, resp |-> Fail("notfound"), wrote |-> FALSE]

(***************************************************************************)
(* Actions                                                                 *)
(***************************************************************************)

Send(r) == net' = [st |-> "sent", req |-> r, resp |-> NoResp]
SendCommit(p) == Send([NoReq EXCEPT !.k = "commit", !.sid = p.sid, !.req = p.req, !.exp = p.exp,
                                    !.snap = [has |-> TRUE, ops |-> p.snap, rev |-> p.srev]])
Pop(cc) == [cc EXCEPT !.queue = Tail(@)]
SetHead(cc, j) == [cc EXCEPT !.queue[1] = j]
HeadIs(kind, steps) == c.queue # << >> /\ Head(c.queue).k = kind /\ Head(c.queue).step \in steps
Reply == IF net.st = "done" THEN net.resp ELSE NetErr
Replied == net.st \in {"done", "fail"}
Busy == c.queue # << >>
\* The next chained job starts in a microtask, before any user event or reload.
JobStarting == c.queue # << >> /\ Head(c.queue).step = "queued" /\ net.st = "none"

\* stageOps, synchronous half. Refused while a Discard is pending.
UserEdits ==
  /\ k.edit < MaxEdits /\ ~JobStarting
  /\ LET v == k.edit + 1
         prev == c.sid
         optSid == IF prev # 0 THEN prev ELSE k.sid + 1
         t == c.clock + 1
         job == [Job("stage") EXCEPT !.create = (prev = 0), !.v = v, !.sub = t,
                  !.before = IF c.lop # 0 THEN c.lop ELSE c.vis, !.revBefore = c.lrev,
                  !.prevSid = prev, !.optSid = optSid]
         c1 == [SetSession(c, [sid |-> optSid, ops |-> v, rev |-> IF prev # 0 THEN c.vrev ELSE 0,
                               dirty |-> TRUE])
                EXCEPT !.lop = v, !.lrev = t, !.clock = t, !.queue = Append(@, job)]
     IN IF c.discards > 0
        THEN /\ k' = [k EXCEPT !.edit = v]
             /\ g' = [g EXCEPT !.newest = v, !.refused = @ \cup {v}]
             /\ UNCHANGED <<c, st, s, net, orphan>>
        ELSE /\ c' = c1
             /\ st' = Persist(c1)
             /\ k' = [k EXCEPT !.edit = v, !.sid = IF prev = 0 THEN @ + 1 ELSE @]
             /\ g' = [g EXCEPT !.newest = v]
             /\ UNCHANGED <<s, net, orphan>>

\* Save button: enabled with staged changes and not busy.
UserSaves ==
  /\ k.saves < MaxSaves /\ ~JobStarting
  /\ ~Busy /\ c.sid # 0 /\ c.dirty
  /\ c' = [c EXCEPT !.queue = Append(@, [Job("commit") EXCEPT !.bops = c.lop, !.brev = c.lrev])]
  /\ k' = [k EXCEPT !.saves = @ + 1]
  /\ UNCHANGED <<st, s, net, orphan, g>>

\* Discard button: enabled when not busy.
UserDiscards ==
  /\ k.discards < MaxDiscards /\ ~JobStarting
  /\ ~Busy /\ (c.sid # 0 \/ c.lop # 0)
  /\ c' = [c EXCEPT !.discards = @ + 1, !.queue = Append(@, Job("discard"))]
  /\ k' = [k EXCEPT !.discards = @ + 1]
  /\ UNCHANGED <<st, s, net, orphan, g>>

\* Reload: page memory is gone; the restore effect reads localStorage.
UserReloads ==
  /\ k.reloads < MaxReloads /\ ~JobStarting
  /\ orphan.st = "none" \/ net.st # "sent"
  /\ orphan' = IF net.st = "sent" THEN net ELSE orphan
  /\ net' = NoNet
  /\ c' = IF st.has
          THEN [InitClient EXCEPT !.lop = st.ops, !.lrev = st.lrev, !.clock = st.lrev,
                                  !.pend = st.pend, !.srv = st.rev,
                                  !.queue = << [Job("restore") EXCEPT !.cur =
                                      [sid |-> st.sid, ops |-> st.ops, rev |-> st.rev, dirty |-> TRUE]] >>]
          ELSE InitClient
  /\ k' = [k EXCEPT !.reloads = @ + 1]
  /\ UNCHANGED <<st, s, g>>

\* The server process restarts: in-memory sessions and stage receipts go.
ServerRestarts ==
  /\ k.restarts < MaxRestarts
  /\ s' = [s EXCEPT !.sess = [i \in Sids |-> NoSrvSess]]
  /\ k' = [k EXCEPT !.restarts = @ + 1]
  /\ UNCHANGED <<c, st, net, orphan, g>>

StageRuns ==
  /\ HeadIs("stage", {"queued"}) /\ net.st = "none"
  /\ LET j == Head(c.queue) IN
     IF j.create THEN
        /\ c' = SetHead(c, [j EXCEPT !.step = "await1", !.cur = Cur(c)])
        /\ Send([NoReq EXCEPT !.k = "create", !.sid = j.optSid, !.ops = j.v])
        /\ UNCHANGED <<st, s, orphan, k, g>>
     ELSE IF c.sid = 0 THEN
        \* "Edit session was cleared before pending changes were staged"
        /\ c' = Pop([c EXCEPT !.tdirty = TRUE])
        /\ UNCHANGED <<st, s, net, orphan, k, g>>
     ELSE
        /\ c' = SetHead(c, [j EXCEPT !.step = "await1", !.cur = Cur(c), !.req = k.req + 1])
        /\ Send([NoReq EXCEPT !.k = "stage", !.sid = c.sid, !.req = k.req + 1, !.exp = c.srv, !.ops = j.v])
        /\ k' = [k EXCEPT !.req = @ + 1]
        /\ UNCHANGED <<st, s, orphan, g>>

StageReplies ==
  /\ HeadIs("stage", {"await1", "await2"}) /\ Replied
  /\ LET j == Head(c.queue)
         r == Reply
     IN IF r.ok THEN
          LET a == Ack(c, j, r) IN
          /\ c' = Pop(a.c)
          /\ st' = IF a.wrote THEN Persist(a.c) ELSE st
          /\ net' = NoNet
          /\ UNCHANGED <<s, orphan, k, g>>
        ELSE IF j.step = "await1" /\ ~j.create THEN
          \* Retry once with the local snapshot and the same request id.
          /\ c' = SetHead(c, [j EXCEPT !.step = "await2"])
          /\ Send([NoReq EXCEPT !.k = "stage", !.sid = j.cur.sid, !.req = j.req, !.exp = c.srv,
                                !.ops = j.v, !.snap = Snap(j.cur)])
          /\ UNCHANGED <<st, s, orphan, k, g>>
        ELSE IF r.code # "network" THEN
          \* ApiError 4xx: roll the edit back and show "Couldn't stage".
          LET c1 == RollBack(c, j) IN
          /\ c' = Pop(c1)
          /\ st' = Persist(c1)
          /\ net' = NoNet
          /\ g' = [g EXCEPT !.refused = @ \cup {j.v}]
          /\ UNCHANGED <<s, orphan, k>>
        ELSE
          /\ c' = Pop([c EXCEPT !.tdirty = TRUE])
          /\ net' = NoNet
          /\ UNCHANGED <<st, s, orphan, k, g>>

CommitRuns ==
  /\ HeadIs("commit", {"queued"}) /\ net.st = "none"
  /\ LET j == Head(c.queue) IN
     IF c.sid = 0 THEN
        /\ c' = Pop(c)
        /\ UNCHANGED <<st, s, net, orphan, k, g>>
     ELSE IF ~c.pend.has /\ c.tdirty THEN
        \* Flush local edits the server has not acknowledged.
        /\ c' = SetHead(c, [j EXCEPT !.step = "flush"])
        /\ Send([NoReq EXCEPT !.k = "stage", !.sid = c.sid, !.req = k.req + 1, !.exp = c.srv,
                              !.ops = j.bops, !.snap = Snap(Cur(c))])
        /\ k' = [k EXCEPT !.req = @ + 1]
        /\ UNCHANGED <<st, s, orphan, g>>
     ELSE IF c.pend.has THEN
        \* Retry the exact held submission.
        /\ c' = SetHead(c, [j EXCEPT !.step = "commit", !.sent = c.pend])
        /\ SendCommit(c.pend)
        /\ UNCHANGED <<st, s, orphan, k, g>>
     ELSE
        LET p == NewPend(c, Cur(c), j, k.req + 1)
            c1 == [c EXCEPT !.pend = p]
        IN /\ c' = SetHead(c1, [j EXCEPT !.step = "commit", !.sent = p])
           /\ st' = Persist(c1)
           /\ SendCommit(p)
           /\ k' = [k EXCEPT !.req = @ + 1]
           /\ UNCHANGED <<s, orphan, g>>

CommitFlushReplies ==
  /\ HeadIs("commit", {"flush"}) /\ Replied
  /\ LET j == Head(c.queue)
         r == Reply
     IN IF r.ok THEN
          LET a == ApplyServer(c, r)
              p == NewPend(a.c, [sid |-> r.sid, ops |-> r.ops, rev |-> r.rev, dirty |-> r.dirty], j, k.req + 1)
              c1 == [a.c EXCEPT !.pend = p]
          IN /\ c' = SetHead(c1, [j EXCEPT !.step = "commit", !.sent = p])
             /\ st' = Persist(c1)
             /\ SendCommit(p)
             /\ k' = [k EXCEPT !.req = @ + 1]
             /\ UNCHANGED <<s, orphan, g>>
        ELSE
          \* "Couldn't save: ... Your changes are still staged."
          /\ c' = Pop(c)
          /\ net' = NoNet
          /\ UNCHANGED <<st, s, orphan, k, g>>

AdoptGhost(sub) ==
  g' = [g EXCEPT !.adoptBad = @ \/ (sub.bops # 0 /\ s.disk # sub.bops /\ sub.bops \notin g.refused),
                 !.adoptTwice = @ \/ sub.req \in g.adopted,
                 !.adopted = @ \cup {sub.req}]

CommitReplies ==
  /\ HeadIs("commit", {"commit"}) /\ Replied
  /\ LET j == Head(c.queue)
         r == Reply
     IN IF r.ok THEN
          LET c1 == Adopt(c, j.sent, r) IN
          /\ c' = Pop(c1)
          /\ st' = Persist(c1)
          /\ net' = NoNet
          /\ AdoptGhost(j.sent)
          /\ UNCHANGED <<s, orphan, k>>
        ELSE
          \* The submission stays held for the next Save.
          /\ c' = Pop(c)
          /\ net' = NoNet
          /\ UNCHANGED <<st, s, orphan, k, g>>

DiscardRuns ==
  /\ HeadIs("discard", {"queued"}) /\ net.st = "none" /\ c.sid # 0
  /\ c' = SetHead(c, [Head(c.queue) EXCEPT !.step = "await"])
  /\ Send([NoReq EXCEPT !.k = "delete", !.sid = c.sid])
  /\ UNCHANGED <<st, s, orphan, k, g>>

DiscardFinishes ==
  /\ \/ HeadIs("discard", {"queued"}) /\ net.st = "none" /\ c.sid = 0
     \/ HeadIs("discard", {"await"}) /\ Replied
  /\ c' = Pop([SetSession(c, NoSess) EXCEPT !.lop = 0, !.lrev = 0, !.pend = NoPend,
                                            !.discards = @ - 1])
  /\ st' = NoStore
  /\ net' = NoNet
  /\ g' = [g EXCEPT !.discarded = @ \cup {v \in 1..k.edit : v # s.disk}]
  /\ UNCHANGED <<s, orphan, k>>

RestoreRuns ==
  /\ HeadIs("restore", {"queued"}) /\ net.st = "none"
  /\ LET j == Head(c.queue) IN
     /\ c' = SetHead(c, [j EXCEPT !.step = "await", !.sent = c.pend])
     /\ IF c.pend.has THEN SendCommit(c.pend)
        ELSE Send([NoReq EXCEPT !.k = "preview", !.sid = j.cur.sid, !.snap = Snap(j.cur)])
     /\ UNCHANGED <<st, s, orphan, k, g>>

RestoreReplies ==
  /\ HeadIs("restore", {"await"}) /\ Replied
  /\ LET j == Head(c.queue)
         r == Reply
         c0 == [c EXCEPT !.srv = Max(@, r.rev)]
     IN IF r.ok /\ j.sent.has THEN
          LET c1 == Adopt(c0, j.sent, r) IN
          /\ c' = Pop(c1)
          /\ st' = Persist(c1)
          /\ net' = NoNet
          /\ AdoptGhost(j.sent)
          /\ UNCHANGED <<s, orphan, k>>
        ELSE IF r.ok THEN
          LET a == ApplyServer(c0, r) IN
          /\ c' = Pop(a.c)
          /\ st' = IF a.wrote THEN Persist(a.c) ELSE st
          /\ net' = NoNet
          /\ UNCHANGED <<s, orphan, k, g>>
        ELSE
          \* "Failed to restore edits": sessionRef stays null.
          /\ c' = Pop(c)
          /\ net' = NoNet
          /\ UNCHANGED <<st, s, orphan, k, g>>

\* A reloaded page's request was sent first, so it settles first.
ServerHandles ==
  /\ net.st = "sent" /\ orphan.st = "none"
  /\ LET out == Serve(s, net.req) IN
     /\ s' = out.srv
     /\ net' = [net EXCEPT !.st = "done", !.resp = out.resp]
     /\ g' = [g EXCEPT !.stale = @ \/ out.resp.code = "revision",
                       !.doubleWrite = @ \/ (out.wrote /\ net.req.req \in g.writtenBy),
                       !.writtenBy = IF out.wrote THEN @ \cup {net.req.req} ELSE @]
  /\ UNCHANGED <<c, st, orphan, k>>

\* The old page's request is settled (landed or lost) before a newer one.
RequestDropped ==
  /\ net.st = "sent" /\ orphan.st = "none" /\ k.faults < MaxFaults
  /\ net' = [net EXCEPT !.st = "fail"]
  /\ k' = [k EXCEPT !.faults = @ + 1]
  /\ UNCHANGED <<c, st, s, orphan, g>>

ResponseLost ==
  /\ net.st = "done" /\ k.faults < MaxFaults
  /\ net' = [net EXCEPT !.st = "fail", !.resp = NoResp]
  /\ k' = [k EXCEPT !.faults = @ + 1]
  /\ UNCHANGED <<c, st, s, orphan, g>>

OrphanLands ==
  /\ orphan.st = "sent"
  /\ LET out == Serve(s, orphan.req) IN
     /\ s' = out.srv
     /\ g' = [g EXCEPT !.doubleWrite = @ \/ (out.wrote /\ orphan.req.req \in g.writtenBy),
                       !.writtenBy = IF out.wrote THEN @ \cup {orphan.req.req} ELSE @]
  /\ orphan' = NoNet
  /\ UNCHANGED <<c, st, net, k>>

OrphanLost ==
  /\ orphan.st = "sent"
  /\ orphan' = NoNet
  /\ UNCHANGED <<c, st, s, net, k, g>>

\* Nothing queued and nothing in flight: the editor rests here.
Settled ==
  /\ ~Busy /\ net.st = "none"
  /\ UNCHANGED vars

Next ==
  \/ UserEdits \/ UserSaves \/ UserDiscards \/ UserReloads \/ ServerRestarts
  \/ StageRuns \/ StageReplies
  \/ CommitRuns \/ CommitFlushReplies \/ CommitReplies
  \/ DiscardRuns \/ DiscardFinishes
  \/ RestoreRuns \/ RestoreReplies
  \/ ServerHandles \/ RequestDropped \/ ResponseLost \/ OrphanLands \/ OrphanLost
  \/ Settled

Spec == Init /\ [][Next]_vars

(***************************************************************************)
(* Rules                                                                   *)
(***************************************************************************)

Restoring == HeadIs("restore", {"queued", "await"})
Shown == IF c.vis # 0 THEN c.vis ELSE s.disk

\* After Discard finishes, the edits it cleared never return to the editor
\* or reach the vault.
DiscardIsFinal ==
  /\ s.disk \notin g.discarded
  /\ c.vis \notin g.discarded
  /\ c.lop \notin g.discarded

\* Outside a restore, the editor shows the newest edit the user made,
\* unless the server refused it or the user discarded it. A late reply
\* never replaces it.
NewestEditShown ==
  (~Restoring /\ g.newest # 0 /\ g.newest \notin g.refused \cup g.discarded)
    => Shown = g.newest

\* One Save submission writes the vault at most once.
SaveWritesOnce == ~g.doubleWrite

\* The client applies one Save's success at most once.
SaveAdoptedOnce == ~g.adoptTwice

\* A Save that reports success wrote the value the editor showed when the
\* user pressed Save.
SaveWritesWhatYouSaw == ~g.adoptBad

\* The server never refuses an edit or a Save because the client sent a
\* revision it should have known was out of date.
NoStaleRevisionRefusal == ~g.stale

\* A Save the client holds for retry is one the server can still accept.
HeldSaveStaysRetryable ==
  c.pend.has =>
    \/ \E x \in s.crc : x.req = c.pend.req /\ x.sid = c.pend.sid /\ x.exp = c.pend.exp
                        /\ x.ops = c.pend.snap
    \/ c.pend.exp = 0
    \/ s.sess[c.pend.sid].live /\ s.sess[c.pend.sid].rev = c.pend.exp
    \/ ~s.sess[c.pend.sid].live /\ Max(1, c.pend.srev) = c.pend.exp
====
