----------------------- MODULE RevocationAndDelivery -----------------------
(* Bounded formal model of request authorization, dual-check enforcement,
   revocation at delivery, assignment-bound replies across VM moves, and
   cross-request splicing / forgery rejection.

   Maps to tools/cloudproto/architecture.html:
   - "Every request passes through the auth server, even when the VM is
     already running. Removing a viewer's access doesn't require restarting
     the dashboard or changing its code."
   - "In the AWS prototype, a Lambda function evaluated a Cedar policy and a
     trusted issuer separately called IsAuthorizedWithToken with the Cognito
     access token. Both had to agree. A forged Lambda approval alone was
     insufficient."
   - "It would bind each request to a Particle ID, deployment, active VM
     assignment, caller, operation, request digest and expiry. It would
     reject responses from an old assignment after a move."
   - "The prototype also demonstrated revoking one viewer while another kept
     reading."
   Also aligns with SPEC-0151-US2 ("Verify authorization before acquisition
   and delivery. A revoked session cannot start sending a queued reply.").

   Explicit trust assumptions & protocol boundaries:
   - Symbolic authentication: Each active VM assignment (particle, assign)
     shares an authenticated reply session key SessionKey(p, a) with the
     off-host Gateway/Auth Server (e.g., AEAD/MAC over the canonical reply
     tuple). The hostile EC2 host cannot forge a reply bearing SessionKey(p, a)
     (forged host replies carry ForgedKey), but CAN replay or splice any
     authentic reply already emitted by ANY VM into the shared relay pool
     onto any other admitted request (including same-VM cross-request
     splicing, cross-particle splicing, and stale-assignment replay).
   - Single authoritative revocation state: authorized[u, p] models the
     single authoritative access-control state checked by the off-host
     Auth Server / AVP IsAuthorizedWithToken once revocation reaches it.
     Upstream identity/webhook propagation lag prior to updating authorized
     is outside this immediate-enforcement boundary.
   - Already-delivered bytes: Revocation blocks queued/in-flight replies not
     yet delivered; it cannot recall responses delivered prior to revocation.

   State-space hygiene (preserving all interleavings & attacks):
   - Sequential request slot allocation (r=1 before r=2) eliminates 2x pure
     request-ID renaming symmetry while allowing both requests in flight.
   - Small relay reply pool (replies) holds concrete reply records with
     (reqId, particle, assign, digest, macKey); Gateway compares actual
     reply fields and session key against reqs[r] and activeAssign with no
     adversary classification oracle.
   - All safety invariants are stated directly over concrete reqs and
     deliveries records (zero ghost violation booleans). *)

EXTENDS Naturals, FiniteSets

CONSTANTS
  \* Defense switches (all TRUE in safe baseline)
  CheckIndependentAVP,        \* Gateway checks authoritative authorized[u, p], not Lambda alone
  AtomicGateAndSend,
  RecheckRevocationAtDelivery,\* Gateway rechecks authoritative authorized[u, p] before delivering reply
  CheckAssignAtDelivery,      \* Gateway rejects replies from evicted/stale VM assignment after move
  CheckReplyBinding,          \* Gateway compares reply (reqId, particle, assign, digest) against request
  CheckReplyAuth,             \* Gateway verifies reply macKey matches SessionKey(particle, assign)
  CheckExpiryAtDelivery,      \* Gateway rejects replies after request expiry
  \* Bounds
  MaxReqs,                    \* Request slots (2)
  MaxTime,                    \* Discrete clock horizon (2)
  MaxForgedReplies            \* Bound on distinct host-forged replies in relay pool (1)

Viewers   == {"u1", "u2"}
Particles == {"A", "B"}
Assigns   == {1, 2}
ReqIDs    == 1..MaxReqs

ReqDigest(r)     == IF r = 1 THEN "d1" ELSE "d2"
SessionKey(p, a) == [particle |-> p, assign |-> a]
ForgedKey        == [particle |-> "FORGED", assign |-> 0]

EmptyReq == [
  status      |-> "unused", queued |-> {},
  viewer      |-> "NONE",
  particle    |-> "NONE",
  assign      |-> 0,
  digest      |-> "NONE",
  expiry      |-> 0,
  authAtAdmit |-> FALSE
]

VARIABLES
  authorized,        \* [u \in Viewers, p \in Particles -> BOOLEAN]: single authoritative auth state
  lambdaForged,      \* BOOLEAN: authorizer Lambda compromised to return always-allow
  activeAssign,      \* [p \in Particles -> Assigns]: active VM assignment generation
  clock,             \* 0..MaxTime
  reqs,              \* [r \in ReqIDs -> request record]
  replies,           \* Small relay pool of concrete reply records [reqId, particle, assign, digest, macKey]
  deliveries,        \* Concrete delivery evidence records (at most MaxReqs elements)
  cover              \* Ghost: isolated rejection milestones (not used in safety invariants)

vars == <<authorized, lambdaForged, activeAssign, clock, reqs, replies, deliveries, cover>>

Init ==
  /\ authorized   = [u \in Viewers, p \in Particles |->
                       IF p = "A" THEN TRUE ELSE (u = "u2")]
  /\ lambdaForged = FALSE
  /\ activeAssign = [p \in Particles |-> 1]
  /\ clock        = 0
  /\ reqs         = [r \in ReqIDs |-> EmptyReq]
  /\ replies      = {}
  /\ deliveries   = {}
  /\ cover        = {}

-----------------------------------------------------------------------------
(* Environment & Adversary transitions *)

\* Authorizer Lambda is compromised (forges always-allow).
CompromiseAuthorizerLambda ==
  /\ ~lambdaForged
  /\ lambdaForged' = TRUE
  /\ UNCHANGED <<authorized, activeAssign, clock, reqs, replies, deliveries, cover>>

\* Revoke u1 on Particle A at ANY interleaving (u2 stays authorized on A!).
RevokeU1OnA ==
  /\ authorized["u1", "A"]
  /\ authorized' = [authorized EXCEPT !["u1", "A"] = FALSE]
  /\ UNCHANGED <<lambdaForged, activeAssign, clock, reqs, replies, deliveries, cover>>

\* Scheduler moves Particle A to a fresh VM assignment (1 -> 2).
MoveVMA ==
  /\ activeAssign["A"] = 1
  /\ activeAssign' = [activeAssign EXCEPT !["A"] = 2]
  /\ UNCHANGED <<authorized, lambdaForged, clock, reqs, replies, deliveries, cover>>

Tick ==
  /\ clock < MaxTime
  /\ clock' = clock + 1
  /\ UNCHANGED <<authorized, lambdaForged, activeAssign, reqs, replies, deliveries, cover>>

-----------------------------------------------------------------------------
(* Request Admission, VM Reply Pool, Host Forgery, and Gateway Delivery *)

LambdaAllows(u, p)          == lambdaForged \/ authorized[u, p]
IndependentAuthAllows(u, p) == authorized[u, p]

\* Gateway admits request r for viewer u on particle p.
\* Canonical slot order (r=1 before r=2) avoids 2x pure slot-renaming symmetry.
AdmitRequest(r, u, p) ==
  /\ reqs[r].status = "unused"
  /\ (r = 2 => reqs[1].status /= "unused")
  /\ LambdaAllows(u, p)
  /\ (CheckIndependentAVP => IndependentAuthAllows(u, p))
  /\ reqs' = [reqs EXCEPT ![r] = [
        status      |-> "admitted", queued |-> {},
        viewer      |-> u,
        particle    |-> p,
        assign      |-> activeAssign[p],
        digest      |-> ReqDigest(r),
        expiry      |-> clock + 1,
        authAtAdmit |-> authorized[u, p]
     ]]
  /\ UNCHANGED <<authorized, lambdaForged, activeAssign, clock, replies, deliveries, cover>>

\* Legitimate VM for (reqs[r].particle, reqs[r].assign) processes admitted
\* request r and emits an authentically signed reply into the shared relay pool.
VMProduceReply(r) ==
  /\ reqs[r].status = "admitted"
  /\ LET p   == reqs[r].particle
         a   == reqs[r].assign
         msg == [
           reqId    |-> r,
           particle |-> p,
           assign   |-> a,
           digest   |-> reqs[r].digest,
           macKey   |-> SessionKey(p, a)
         ]
     IN /\ msg \notin replies
        /\ replies' = replies \cup {msg}
  /\ UNCHANGED <<authorized, lambdaForged, activeAssign, clock, reqs, deliveries, cover>>

\* Hostile host injects a forged reply matching request r's plaintext fields
\* (reqId, particle, assign, digest) without the VM's session key (ForgedKey).
HostForgeReply(r) ==
  /\ reqs[r].status = "admitted"
  /\ Cardinality({m \in replies : m.macKey = ForgedKey}) < MaxForgedReplies
  /\ LET msg == [
           reqId    |-> r,
           particle |-> reqs[r].particle,
           assign   |-> reqs[r].assign,
           digest   |-> reqs[r].digest,
           macKey   |-> ForgedKey
         ]
     IN /\ msg \notin replies
        /\ replies' = replies \cup {msg}
  /\ UNCHANGED <<authorized, lambdaForged, activeAssign, clock, reqs, deliveries, cover>>

\* Gateway evaluates ANY reply m currently in the untrusted relay pool against
\* admitted request r — comparing concrete reply fields and session key against
\* reqs[r] and activeAssign (no adversary classification oracle).
DeliverReply(r, m) ==
  /\ reqs[r].status \in {"admitted", "queued"}
  /\ m \in replies
  /\ LET u           == reqs[r].viewer
         p           == reqs[r].particle
         expectedKey == SessionKey(p, reqs[r].assign)
         authNow     == authorized[u, p]
         assignNow   == activeAssign[p]
         assignMatch == reqs[r].assign = assignNow /\ m.assign = assignNow
         fieldsMatch == /\ m.reqId    = r
                        /\ m.particle = p
                        /\ m.assign   = reqs[r].assign
                        /\ m.digest   = reqs[r].digest
         authMatch   == m.macKey = expectedKey
         freshNow    == clock <= reqs[r].expiry
         rec == [
           reqId            |-> r,
           viewer           |-> u,
           particle         |-> p,
           reqAssign        |-> reqs[r].assign,
           reqDigest        |-> reqs[r].digest,
           reqExpiry        |-> reqs[r].expiry,
           reply            |-> m,
           authMap          |-> authorized,
           assignAtDelivery |-> assignNow,
           clockAtDelivery  |-> clock
         ]
         passes == /\ (RecheckRevocationAtDelivery => authNow)
                   /\ (CheckAssignAtDelivery => assignMatch)
                   /\ (CheckReplyBinding => fieldsMatch)
                   /\ (CheckReplyAuth => authMatch)
                   /\ (CheckExpiryAtDelivery => freshNow)
     IN IF ~AtomicGateAndSend /\ reqs[r].status = "admitted"
        THEN /\ passes
             /\ reqs' = [reqs EXCEPT ![r].status = "queued", ![r].queued = {m}]
             /\ UNCHANGED deliveries
        ELSE /\ IF AtomicGateAndSend THEN passes ELSE m \in reqs[r].queued
             /\ reqs' = [reqs EXCEPT ![r].status = "delivered"]
             /\ deliveries' = deliveries \cup {rec}
  /\ UNCHANGED <<authorized, lambdaForged, activeAssign, clock, replies, cover>>

\* Gateway explicitly rejects a relay reply m for request r when any delivery
\* gate fails. Cover tags record isolated single-cause rejections so covers
\* prove each check fires independently rather than being masked by another gate.
RejectReplyAtDelivery(r, m) ==
  /\ reqs[r].status = "admitted"
  /\ m \in replies
  /\ LET u           == reqs[r].viewer
         p           == reqs[r].particle
         expectedKey == SessionKey(p, reqs[r].assign)
         revFail     == ~authorized[u, p]
         assignFail  == reqs[r].assign /= activeAssign[p] \/ m.assign /= activeAssign[p]
         bindFail    == m.reqId /= r \/ m.particle /= p \/ m.assign /= reqs[r].assign \/ m.digest /= reqs[r].digest
         authFail    == m.macKey /= expectedKey
         expiryFail  == clock > reqs[r].expiry
         revBlocked    == RecheckRevocationAtDelivery /\ revFail
         assignBlocked == CheckAssignAtDelivery       /\ assignFail
         bindBlocked   == CheckReplyBinding           /\ bindFail
         authBlocked   == CheckReplyAuth              /\ authFail
         expiryBlocked == CheckExpiryAtDelivery       /\ expiryFail
     IN /\ (revBlocked \/ assignBlocked \/ bindBlocked \/ authBlocked \/ expiryBlocked)
        /\ reqs' = [reqs EXCEPT ![r].status = "rejected"]
        /\ cover' = cover
                    \cup (IF revBlocked /\ ~assignFail /\ ~bindFail /\ ~authFail /\ ~expiryFail
                          THEN {"inflight_revocation_blocked"} ELSE {})
                    \cup (IF assignBlocked /\ ~revFail /\ ~bindFail /\ ~authFail /\ ~expiryFail
                          THEN {"stale_assign_reply_blocked"} ELSE {})
                    \cup (IF bindBlocked /\ ~authFail /\ ~revFail /\ ~assignFail /\ ~expiryFail
                          THEN {"spliced_reply_blocked"} ELSE {})
                    \cup (IF authBlocked /\ ~bindFail /\ ~revFail /\ ~assignFail /\ ~expiryFail
                          THEN {"forged_reply_blocked"} ELSE {})
                    \cup (IF bindBlocked /\ authBlocked /\ m.macKey /= ForgedKey /\ m.particle /= p /\ ~revFail /\ ~assignFail /\ ~expiryFail
                          THEN {"cross_particle_splice_blocked"} ELSE {})
                    \cup (IF expiryBlocked /\ ~revFail /\ ~assignFail /\ ~bindFail /\ ~authFail
                          THEN {"expired_reply_blocked"} ELSE {})
  /\ UNCHANGED <<authorized, lambdaForged, activeAssign, clock, replies, deliveries>>

Next ==
  \/ CompromiseAuthorizerLambda
  \/ RevokeU1OnA
  \/ MoveVMA
  \/ Tick
  \/ \E r \in ReqIDs, u \in Viewers, p \in Particles : AdmitRequest(r, u, p)
  \/ \E r \in ReqIDs : VMProduceReply(r)
  \/ \E r \in ReqIDs : HostForgeReply(r)
  \/ \E r \in ReqIDs, m \in replies : DeliverReply(r, m)
  \/ \E r \in ReqIDs, m \in replies : RejectReplyAtDelivery(r, m)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Safety invariants — non-tautological over concrete reqs & deliveries *)

NoDeliveryToRevokedViewer ==
  \A d \in deliveries : d.authMap[d.viewer, d.particle]

ForgedLambdaCannotAuthorize ==
  \A r \in ReqIDs :
    reqs[r].status /= "unused" => reqs[r].authAtAdmit

NoDeliveryFromStaleAssignment ==
  \A d \in deliveries :
    /\ d.reqAssign = d.assignAtDelivery
    /\ d.reply.assign = d.assignAtDelivery

NoMismatchedOrForgedReply ==
  \A d \in deliveries :
    /\ d.reply.reqId    = d.reqId
    /\ d.reply.particle = d.particle
    /\ d.reply.assign   = d.reqAssign
    /\ d.reply.digest   = d.reqDigest
    /\ d.reply.macKey   = SessionKey(d.particle, d.reqAssign)

NoExpiredDelivery ==
  \A d \in deliveries : d.clockAtDelivery <= d.reqExpiry

-----------------------------------------------------------------------------
(* Nonvacuity cover invariants: MUST be violated in baseline config! *)

CoverRevocationAndPeerSurvival ==
  ~( /\ "inflight_revocation_blocked" \in cover
     /\ \E d \in deliveries :
          /\ d.viewer = "u2"
          /\ d.particle = "A"
          /\ ~d.authMap["u1", "A"] )

CoverMoveBlocksOldServesNew ==
  ~( /\ "stale_assign_reply_blocked" \in cover
     /\ \E d \in deliveries :
          /\ d.particle = "A"
          /\ d.reqAssign = 2
          /\ d.reply.assign = 2
          /\ d.assignAtDelivery = 2 )

CoverSpliceAndForgeryBlocked ==
  ~({"spliced_reply_blocked", "forged_reply_blocked"} \subseteq cover)

CoverCrossParticleSpliceAndExpiry ==
  ~({"cross_particle_splice_blocked", "expired_reply_blocked"} \subseteq cover)

=============================================================================
