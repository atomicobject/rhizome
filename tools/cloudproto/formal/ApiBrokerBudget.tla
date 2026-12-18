------------------------- MODULE ApiBrokerBudget -------------------------
(* Bounded formal model of one-use API authorization, live challenge approval,
   IAM role separation, atomic per-Particle/global budget and rate-limit
   reservation, and independent grant/approval expiry enforcement.

   Maps to tools/cloudproto/architecture.html (#api-keys):
   - "It identifies A from the active VM assignment. The app can't charge B by
     putting B's ID in the request."
   - "The auth server signs a short-lived approval for one call. It covers the
     Particle, viewer, exact report content, model, output limit, expiration
     and a unique request ID."
   - "Say A has $1 left in its budget. Two requests arrive together, each
     costing at most 70c. Lambda uses one DynamoDB transaction to record the
     request ID and reserve the maximum cost against A's budget and the
     platform budget. The transaction succeeds only if the ID is new and both
     budgets have enough left."
   - "IAM separates the two roles. The auth server can approve an existing
     challenge. Lambda can create and consume challenges, but cannot approve
     them. The same transaction that reserves spend consumes the approval and
     rejects a reused request ID. If the provider times out, the reservation
     remains. Retrying with the same ID cannot trigger another paid call."
   Also aligns with tools/cloudproto/aws/modelbroker/ledger.go and README.md.

   Explicit trust assumptions (outside the dynamic state machine):
   - Provider API key isolation: AWS Secrets Manager holds the provider API key
     and only the private Broker Lambda execution IAM role has
     secretsmanager:GetSecretValue; VMs, EC2 hosts, and the Auth Server never
     possess or receive provider credentials. (Not modeled as a static invariant.)
   - Unforgeable grant signatures: compromised vmA cannot forge or mutate
     signed grant fields in grants[r]; it may only supply arbitrary request
     fields (including claiming Particle B or tampered payload/cost) to the
     Broker Lambda.
   - Trusted active VM assignment table: AssignedParticle(v) reflects the
     authoritative control-plane VM-to-Particle mapping.
   - DynamoDB TransactWriteItems serializability when AtomicReserve = TRUE.

   State-space hygiene (preserving all concurrency & attack paths):
   - Canonical grant/worker allocation order (r=1 before r=2; idle worker 1
     before idle worker 2) removes pure label symmetry while preserving full
     two-worker concurrency and concurrent replay/budget races.
   - Boolean violation ghosts replace ever-growing audit sets. *)

EXTENDS Naturals, FiniteSets

CONSTANTS
  \* Defense switches (all TRUE in safe baseline)
  BindParticleFromAssignment,\* Auth server derives particle from active VM assignment
  VerifyGrantDigest,         \* Broker & Auth server independently compare request fields to signed grant
  RequireLiveChallenge,      \* Broker requires approved live Authority challenge before commit
  EnforceApprovalExpiry,     \* Broker rejects expired Authority approval (clock > approvedUntil)
  EnforceGrantExpiry,        \* Broker checks signed grant deadline (clock <= grants[r].expiry) at reservation
  EnforceIamSeparation,      \* Only Auth Server can approve Authority challenges
  EnforceOneUseNonce,        \* Atomic transaction checks requestID not already in Ledger
  AtomicReserve,             \* Check + consume + budget/rate update is ONE DynamoDB transaction
  AtomicGateAndSend,
  RecheckRevocationAtDelivery,\* Auth Server rechecks live access before delivering answer
  \* Numeric parameters
  ParticleBudget,            \* Per-particle spend ceiling (10 in baseline; 20 in global/rate/retry cfgs)
  GlobalBudget,              \* Platform-wide spend ceiling (20 in baseline; 12 in global; 30 in rate/retry)
  RateLimit,                 \* Per-particle call limit in window (2 in budget/retry cfgs; 1 in rate cfg)
  BaseCost,                  \* Signed standard request max cost (7 in budget cfgs; 4 in rate/retry cfgs)
  TamperedCost,              \* Compromised VM tampered/upgraded model cost (9)
  MaxTime                    \* Discrete clock horizon (3; makes grant expiry clock > expiry reachable)

Particles == {"A", "B"}
VMs       == {"vmA", "vmB"}
ReqIDs    == {1, 2}
Workers   == {1, 2}

AssignedParticle(v) == IF v = "vmA" THEN "A" ELSE "B"
OtherWorker(w)      == IF w = 1 THEN 2 ELSE 1
Min(a, b)           == IF a <= b THEN a ELSE b

NoGrant == [signed |-> FALSE, vm |-> "NONE", particle |-> "NONE",
            payload |-> "NONE", cost |-> 0, expiry |-> 0]
NoChal  == [present |-> FALSE, challenge |-> 0, particle |-> "NONE",
            payload |-> "NONE", cost |-> 0, approved |-> FALSE,
            approvedUntil |-> 0, approvedBy |-> "NONE",
            revokedAtApprove |-> FALSE]
IdleWorker == [phase |-> "idle", reqId |-> 0, challenge |-> 0,
               particle |-> "NONE", vm |-> "NONE", payload |-> "NONE",
               cost |-> 0, approvedBy |-> "NONE", revokedBeforeApproval |-> FALSE,
               expiredAtConsume |-> FALSE, grantExpiredAtConsume |-> FALSE,
               wasConcurrentlyApproved |-> FALSE, isPostTimeoutRetry |-> FALSE]

VARIABLES
  revoked,            \* [p \in Particles -> BOOLEAN]: live viewer revocation state
  clock,              \* 0..MaxTime
  grants,             \* [r \in ReqIDs -> signed grant record]
  authority,          \* [r \in ReqIDs -> DynamoDB Authority challenge row]
  nextChal,           \* Monotonic challenge nonce counter (bounded <= 3)
  ledgerNonces,       \* SUBSET ReqIDs: consumed request IDs in DynamoDB Ledger
  particleSpent,      \* [p \in Particles -> Nat]: reserved spend per particle
  globalSpent,        \* Nat: reserved spend across platform
  particleCalls,      \* [p \in Particles -> Nat]: per-particle rate-limit counter
  workers,            \* [w \in Workers -> concurrent Broker Lambda invocation state]
  providerCalls,      \* [r \in ReqIDs -> Nat]: total outbound provider HTTP calls for r
  timedOutReqs,       \* SUBSET ReqIDs: request IDs whose provider call timed out
  badCrossParticle,   \* Ghost: outbound call billed a particle other than caller VM's assignment
  badTamperedCall,    \* Ghost: outbound call payload/cost differed from signed grant
  badUnapprovedCall,  \* Ghost: outbound call lacked fresh Auth Server approval
  badExpiredApproval, \* Ghost: outbound call consumed an expired Authority approval
  badExpiredGrant,    \* Ghost: outbound call consumed an expired signed grant
  badRevokedAnswer,   \* Ghost: model answer delivered to revoked viewer
  cover               \* Ghost: nonvacuity milestones reached

vars == <<revoked, clock, grants, authority, nextChal, ledgerNonces,
          particleSpent, globalSpent, particleCalls, workers, providerCalls,
          timedOutReqs, badCrossParticle, badTamperedCall, badUnapprovedCall,
          badExpiredApproval, badExpiredGrant, badRevokedAnswer, cover>>

Init ==
  /\ revoked            = [p \in Particles |-> FALSE]
  /\ clock              = 0
  /\ grants             = [r \in ReqIDs |-> NoGrant]
  /\ authority          = [r \in ReqIDs |-> NoChal]
  /\ nextChal           = 1
  /\ ledgerNonces       = {}
  /\ particleSpent      = [p \in Particles |-> 0]
  /\ globalSpent        = 0
  /\ particleCalls      = [p \in Particles |-> 0]
  /\ workers            = [w \in Workers |-> IdleWorker]
  /\ providerCalls      = [r \in ReqIDs |-> 0]
  /\ timedOutReqs       = {}
  /\ badCrossParticle   = FALSE
  /\ badTamperedCall    = FALSE
  /\ badUnapprovedCall  = FALSE
  /\ badExpiredApproval = FALSE
  /\ badExpiredGrant    = FALSE
  /\ badRevokedAnswer   = FALSE
  /\ cover              = {}

-----------------------------------------------------------------------------
(* Auth Server grant signing, revocation, and clock *)

SignGrant(r, v, claimedP) ==
  /\ ~grants[r].signed
  /\ (r = 2 => grants[1].signed)
  /\ (v = "vmB" => claimedP = "B")
  /\ LET p == IF BindParticleFromAssignment THEN AssignedParticle(v) ELSE claimedP
     IN /\ ~revoked[p]
        /\ grants' = [grants EXCEPT ![r] = [
              signed   |-> TRUE,
              vm       |-> v,
              particle |-> p,
              payload  |-> "ok",
              cost     |-> BaseCost,
              expiry   |-> Min(clock + 2, MaxTime)
           ]]
  /\ UNCHANGED <<revoked, clock, authority, nextChal, ledgerNonces,
                 particleSpent, globalSpent, particleCalls, workers,
                 providerCalls, timedOutReqs, badCrossParticle,
                 badTamperedCall, badUnapprovedCall, badExpiredApproval,
                 badExpiredGrant, badRevokedAnswer, cover>>

RevokeA ==
  /\ ~revoked["A"]
  /\ revoked' = [revoked EXCEPT !["A"] = TRUE]
  /\ UNCHANGED <<clock, grants, authority, nextChal, ledgerNonces,
                 particleSpent, globalSpent, particleCalls, workers,
                 providerCalls, timedOutReqs, badCrossParticle,
                 badTamperedCall, badUnapprovedCall, badExpiredApproval,
                 badExpiredGrant, badRevokedAnswer, cover>>

Tick ==
  /\ clock < MaxTime
  /\ clock' = clock + 1
  /\ UNCHANGED <<revoked, grants, authority, nextChal, ledgerNonces,
                 particleSpent, globalSpent, particleCalls, workers,
                 providerCalls, timedOutReqs, badCrossParticle,
                 badTamperedCall, badUnapprovedCall, badExpiredApproval,
                 badExpiredGrant, badRevokedAnswer, cover>>

-----------------------------------------------------------------------------
(* Broker Lambda invocation & live one-time Authority challenge *)

GrantFieldsMatch(r, reqP, reqPay, reqCost) ==
  /\ reqP    = grants[r].particle
  /\ reqPay  = grants[r].payload
  /\ reqCost = grants[r].cost

InvokeBroker(w, r, reqP, reqPay, reqCost) ==
  /\ workers[w].phase = "idle"
  /\ (w = 2 => workers[1].phase /= "idle")
  /\ grants[r].signed
  /\ clock <= grants[r].expiry
  /\ nextChal <= 3
  /\ (grants[r].vm = "vmB" => GrantFieldsMatch(r, reqP, reqPay, reqCost))
  /\ LET fieldsMatch == GrantFieldsMatch(r, reqP, reqPay, reqCost)
         onlyCrossP  == reqP /= grants[r].particle /\ reqPay = grants[r].payload /\ reqCost = grants[r].cost
         onlyTamper  == reqP = grants[r].particle /\ (reqPay /= grants[r].payload \/ reqCost /= grants[r].cost)
         newCover    == (IF onlyCrossP THEN {"cross_particle_broker_blocked"} ELSE {})
                        \cup (IF onlyTamper THEN {"tampered_grant_blocked"} ELSE {})
     IN IF VerifyGrantDigest /\ ~fieldsMatch
        THEN /\ newCover \ cover /= {}
             /\ cover' = cover \cup newCover
             /\ UNCHANGED <<authority, nextChal, workers>>
        ELSE /\ ~authority[r].present
             /\ authority' = [authority EXCEPT ![r] = [
                   present          |-> TRUE,
                   challenge        |-> nextChal,
                   particle         |-> reqP,
                   payload          |-> reqPay,
                   cost             |-> reqCost,
                   approved         |-> FALSE,
                   approvedUntil    |-> 0,
                   approvedBy       |-> "NONE",
                   revokedAtApprove |-> FALSE
                ]]
             /\ nextChal' = nextChal + 1
             /\ workers' = [workers EXCEPT ![w] = [
                   phase                   |-> "waiting_approval",
                   reqId                   |-> r,
                   challenge               |-> nextChal,
                   particle                |-> reqP,
                   vm                      |-> grants[r].vm,
                   payload                 |-> reqPay,
                   cost                    |-> reqCost,
                   approvedBy              |-> "NONE",
                   revokedBeforeApproval   |-> FALSE,
                   expiredAtConsume        |-> FALSE,
                   grantExpiredAtConsume   |-> FALSE,
                   wasConcurrentlyApproved |-> FALSE,
                   isPostTimeoutRetry      |-> (r \in timedOutReqs)
                ]]
             /\ cover' = cover
  /\ UNCHANGED <<revoked, clock, grants, ledgerNonces, particleSpent,
                 globalSpent, particleCalls, providerCalls, timedOutReqs,
                 badCrossParticle, badTamperedCall, badUnapprovedCall,
                 badExpiredApproval, badExpiredGrant, badRevokedAnswer>>

AuthApproveChallenge(r) ==
  /\ authority[r].present
  /\ ~authority[r].approved
  /\ grants[r].signed
  /\ clock <= grants[r].expiry
  /\ (VerifyGrantDigest =>
        /\ authority[r].particle = grants[r].particle
        /\ authority[r].payload  = grants[r].payload
        /\ authority[r].cost     = grants[r].cost)
  /\ IF ~revoked[authority[r].particle]
     THEN /\ authority' = [authority EXCEPT ![r].approved         = TRUE,
                                            ![r].approvedUntil    = Min(clock + 1, MaxTime),
                                            ![r].approvedBy       = "auth_server",
                                            ![r].revokedAtApprove = FALSE]
          /\ cover' = cover
     ELSE /\ authority' = [authority EXCEPT ![r] = NoChal]
          /\ cover' = cover \cup (IF r \notin ledgerNonces
                                  THEN {"revocation_blocked_challenge"}
                                  ELSE {})
  /\ UNCHANGED <<revoked, clock, grants, nextChal, ledgerNonces, particleSpent,
                 globalSpent, particleCalls, workers, providerCalls, timedOutReqs,
                 badCrossParticle, badTamperedCall, badUnapprovedCall,
                 badExpiredApproval, badExpiredGrant, badRevokedAnswer>>

ForgedSelfApprove(r) ==
  /\ ~EnforceIamSeparation
  /\ authority[r].present
  /\ ~authority[r].approved
  /\ authority' = [authority EXCEPT ![r].approved         = TRUE,
                                    ![r].approvedUntil    = Min(clock + 1, MaxTime),
                                    ![r].approvedBy       = "forged",
                                    ![r].revokedAtApprove = revoked[authority[r].particle]]
  /\ UNCHANGED <<revoked, clock, grants, nextChal, ledgerNonces, particleSpent,
                 globalSpent, particleCalls, workers, providerCalls, timedOutReqs,
                 badCrossParticle, badTamperedCall, badUnapprovedCall,
                 badExpiredApproval, badExpiredGrant, badRevokedAnswer, cover>>

-----------------------------------------------------------------------------
(* Atomic TransactWriteItems vs Non-Atomic Check-Then-Charge *)

ChallengeValidFor(w) ==
  LET r == workers[w].reqId
  IN /\ authority[r].present
     /\ authority[r].challenge = workers[w].challenge
     /\ authority[r].approved
     /\ (EnforceApprovalExpiry => clock <= authority[r].approvedUntil)

GrantNotExpiredFor(w) ==
  clock <= grants[workers[w].reqId].expiry

BudgetAndRateOK(p, cost) ==
  /\ particleSpent[p] + cost <= ParticleBudget
  /\ globalSpent + cost <= GlobalBudget
  /\ particleCalls[p] + 1 <= RateLimit

\* True when peer worker ow already holds a distinct, fresh, unexpired grant
\* with a valid live Auth Server approval concurrently with worker w.
ConcurrentValidPeer(w, ow) ==
  LET r1 == workers[w].reqId
      r2 == workers[ow].reqId
  IN /\ workers[ow].phase = "waiting_approval"
     /\ r2 /= r1
     /\ r2 \notin ledgerNonces
     /\ ChallengeValidFor(ow)
     /\ GrantNotExpiredFor(ow)

AtomicConsumeAndReserve(w) ==
  /\ AtomicReserve
  /\ workers[w].phase = "waiting_approval"
  /\ LET r  == workers[w].reqId
         p  == workers[w].particle
         c  == workers[w].cost
         ow == OtherWorker(w)
         peerReady == ConcurrentValidPeer(w, ow)
     IN /\ (RequireLiveChallenge => ChallengeValidFor(w))
        /\ (EnforceGrantExpiry   => GrantNotExpiredFor(w))
        /\ (EnforceOneUseNonce   => r \notin ledgerNonces)
        /\ BudgetAndRateOK(p, c)
        /\ LET hasMatch == authority[r].present /\ authority[r].challenge = workers[w].challenge
               appBy == IF hasMatch THEN authority[r].approvedBy ELSE "bypassed"
               revBefore == IF hasMatch /\ authority[r].approved
                            THEN authority[r].revokedAtApprove ELSE revoked[p]
               expAppNow == hasMatch /\ authority[r].approved /\ (clock > authority[r].approvedUntil)
               expGrantNow == clock > grants[r].expiry
               wUpdated == [workers EXCEPT
                              ![w].phase                   = "reserved",
                              ![w].challenge               = 0,
                              ![w].approvedBy              = appBy,
                              ![w].revokedBeforeApproval   = revBefore,
                              ![w].expiredAtConsume        = expAppNow,
                              ![w].grantExpiredAtConsume   = expGrantNow,
                              ![w].wasConcurrentlyApproved = FALSE,
                              ![w].isPostTimeoutRetry      = FALSE]
           IN /\ authority' = IF hasMatch
                              THEN [authority EXCEPT ![r] = NoChal]
                              ELSE authority
              /\ ledgerNonces'  = ledgerNonces \cup {r}
              /\ particleSpent' = [particleSpent EXCEPT ![p] = @ + c]
              /\ globalSpent'   = globalSpent + c
              /\ particleCalls' = [particleCalls EXCEPT ![p] = @ + 1]
              /\ workers' = IF peerReady
                            THEN [wUpdated EXCEPT ![ow].wasConcurrentlyApproved = TRUE]
                            ELSE wUpdated
  /\ UNCHANGED <<revoked, clock, grants, nextChal, providerCalls, timedOutReqs,
                 badCrossParticle, badTamperedCall, badUnapprovedCall,
                 badExpiredApproval, badExpiredGrant, badRevokedAnswer, cover>>

NonAtomicCheck(w) ==
  /\ ~AtomicReserve
  /\ workers[w].phase = "waiting_approval"
  /\ LET r == workers[w].reqId
         p == workers[w].particle
         c == workers[w].cost
         hasMatch == authority[r].present /\ authority[r].challenge = workers[w].challenge
         appBy == IF hasMatch THEN authority[r].approvedBy ELSE "bypassed"
         revBefore == IF hasMatch /\ authority[r].approved
                      THEN authority[r].revokedAtApprove ELSE revoked[p]
         expAppNow == hasMatch /\ authority[r].approved /\ (clock > authority[r].approvedUntil)
         expGrantNow == clock > grants[r].expiry
     IN /\ (RequireLiveChallenge => ChallengeValidFor(w))
        /\ (EnforceGrantExpiry   => GrantNotExpiredFor(w))
        /\ (EnforceOneUseNonce   => r \notin ledgerNonces)
        /\ BudgetAndRateOK(p, c)
        /\ workers' = [workers EXCEPT ![w].phase                   = "checked",
                                      ![w].approvedBy              = appBy,
                                      ![w].revokedBeforeApproval   = revBefore,
                                      ![w].expiredAtConsume        = expAppNow,
                                      ![w].grantExpiredAtConsume   = expGrantNow,
                                      ![w].wasConcurrentlyApproved = FALSE,
                                      ![w].isPostTimeoutRetry      = FALSE]
  /\ UNCHANGED <<revoked, clock, grants, authority, nextChal, ledgerNonces,
                 particleSpent, globalSpent, particleCalls, providerCalls,
                 timedOutReqs, badCrossParticle, badTamperedCall,
                 badUnapprovedCall, badExpiredApproval, badExpiredGrant,
                 badRevokedAnswer, cover>>

NonAtomicCommit(w) ==
  /\ ~AtomicReserve
  /\ workers[w].phase = "checked"
  /\ LET r == workers[w].reqId
         p == workers[w].particle
         c == workers[w].cost
     IN /\ authority'     = [authority EXCEPT ![r] = NoChal]
        /\ ledgerNonces'  = ledgerNonces \cup {r}
        /\ particleSpent' = [particleSpent EXCEPT ![p] = @ + c]
        /\ globalSpent'   = globalSpent + c
        /\ particleCalls' = [particleCalls EXCEPT ![p] = @ + 1]
        /\ workers'       = [workers EXCEPT ![w].phase     = "reserved",
                                            ![w].challenge = 0]
  /\ UNCHANGED <<revoked, clock, grants, nextChal, providerCalls, timedOutReqs,
                 badCrossParticle, badTamperedCall, badUnapprovedCall,
                 badExpiredApproval, badExpiredGrant, badRevokedAnswer, cover>>

WorkerRejectAndReset(w) ==
  /\ workers[w].phase = "waiting_approval"
  /\ LET r == workers[w].reqId
         p == workers[w].particle
         c == workers[w].cost
         dupNonce   == EnforceOneUseNonce /\ (r \in ledgerNonces)
         overPart   == particleSpent[p] + c > ParticleBudget
         overGlob   == globalSpent + c > GlobalBudget
         overBudget == overPart \/ overGlob
         overRate   == particleCalls[p] + 1 > RateLimit
         noChal     == ~authority[r].present \/ authority[r].challenge /= workers[w].challenge
         hasApp     == authority[r].present /\ authority[r].challenge = workers[w].challenge /\ authority[r].approved
         expChal    == EnforceApprovalExpiry /\ hasApp /\ (clock > authority[r].approvedUntil)
         expGrant   == EnforceGrantExpiry /\ (clock > grants[r].expiry)
         \* Strict nonvacuity cover milestones:
         validFreshRace ==
           /\ workers[w].wasConcurrentlyApproved
           /\ r \notin ledgerNonces
           /\ ChallengeValidFor(w)
           /\ GrantNotExpiredFor(w)
         covParticleRace ==
           validFreshRace /\ overPart /\ ~overGlob /\ ~overRate
         covGlobalRace ==
           validFreshRace /\ overGlob /\ ~overPart /\ ~overRate /\ (particleSpent[p] = 0)
         covRateRace ==
           validFreshRace /\ overRate /\ ~overPart /\ ~overGlob
         covTimeoutRetry ==
           /\ dupNonce
           /\ workers[w].isPostTimeoutRetry
           /\ r \in timedOutReqs
           /\ ChallengeValidFor(w)
           /\ GrantNotExpiredFor(w)
           /\ BudgetAndRateOK(p, c)
         covExpApproval ==
           expChal /\ GrantNotExpiredFor(w) /\ (r \notin ledgerNonces)
         covExpGrant ==
           expGrant /\ hasApp /\ (clock <= authority[r].approvedUntil) /\ (r \notin ledgerNonces)
     IN /\ (dupNonce \/ overBudget \/ overRate \/ noChal \/ expChal \/ expGrant)
        /\ authority' = IF authority[r].present /\ authority[r].challenge = workers[w].challenge
                        THEN [authority EXCEPT ![r] = NoChal]
                        ELSE authority
        /\ workers' = [workers EXCEPT ![w] = IdleWorker]
        /\ cover' = cover
                    \cup (IF covParticleRace THEN {"particle_budget_race_blocked"} ELSE {})
                    \cup (IF covGlobalRace   THEN {"global_budget_race_blocked"}   ELSE {})
                    \cup (IF covRateRace     THEN {"rate_limit_race_blocked"}      ELSE {})
                    \cup (IF covTimeoutRetry THEN {"timeout_retry_nonce_blocked"}  ELSE {})
                    \cup (IF covExpApproval  THEN {"expired_approval_blocked"}     ELSE {})
                    \cup (IF covExpGrant     THEN {"expired_grant_blocked"}        ELSE {})
  /\ UNCHANGED <<revoked, clock, grants, nextChal, ledgerNonces, particleSpent,
                 globalSpent, particleCalls, providerCalls, timedOutReqs,
                 badCrossParticle, badTamperedCall, badUnapprovedCall,
                 badExpiredApproval, badExpiredGrant, badRevokedAnswer>>

-----------------------------------------------------------------------------
(* Outbound External Provider Call & Answer Delivery *)

ProviderCall(w, timedOut) ==
  /\ workers[w].phase = "reserved"
  /\ timedOut \in BOOLEAN
  /\ LET r == workers[w].reqId
     IN /\ providerCalls'      = [providerCalls EXCEPT ![r] = @ + 1]
        /\ timedOutReqs'       = IF timedOut THEN timedOutReqs \cup {r} ELSE timedOutReqs
        /\ badCrossParticle'   = (badCrossParticle   \/ (workers[w].particle /= AssignedParticle(grants[r].vm)))
        /\ badTamperedCall'    = (badTamperedCall    \/ (workers[w].payload /= grants[r].payload \/ workers[w].cost /= grants[r].cost))
        /\ badUnapprovedCall'  = (badUnapprovedCall  \/ (workers[w].approvedBy /= "auth_server" \/ workers[w].revokedBeforeApproval))
        /\ badExpiredApproval' = (badExpiredApproval \/ workers[w].expiredAtConsume)
        /\ badExpiredGrant'    = (badExpiredGrant    \/ workers[w].grantExpiredAtConsume)
        /\ workers' = IF timedOut
                      THEN [workers EXCEPT ![w] = IdleWorker]
                      ELSE [workers EXCEPT ![w] = [IdleWorker EXCEPT !.phase    = "replied",
                                                                     !.particle = workers[w].particle]]
  /\ UNCHANGED <<revoked, clock, grants, authority, nextChal, ledgerNonces,
                 particleSpent, globalSpent, particleCalls, badRevokedAnswer, cover>>

DeliverAnswer(w) ==
  /\ workers[w].phase \in {"replied", "queued"}
  /\ LET p == workers[w].particle
         checkNow == workers[w].phase = "replied"
     IN IF checkNow /\ RecheckRevocationAtDelivery /\ revoked[p]
        THEN /\ workers' = [workers EXCEPT ![w] = IdleWorker]
             /\ cover'   = cover \cup {"answer_blocked_by_revocation"}
             /\ UNCHANGED badRevokedAnswer
        ELSE IF checkNow /\ ~AtomicGateAndSend
        THEN /\ workers' = [workers EXCEPT ![w].phase = "queued"]
             /\ UNCHANGED <<cover, badRevokedAnswer>>
        ELSE /\ workers' = [workers EXCEPT ![w] = IdleWorker]
             /\ badRevokedAnswer' = (badRevokedAnswer \/ revoked[p])
             /\ cover' = cover \cup {"answer_delivered"}
  /\ UNCHANGED <<revoked, clock, grants, authority, nextChal, ledgerNonces,
                 particleSpent, globalSpent, particleCalls, providerCalls,
                 timedOutReqs, badCrossParticle, badTamperedCall,
                 badUnapprovedCall, badExpiredApproval, badExpiredGrant>>

Next ==
  \/ \E r \in ReqIDs, v \in VMs, cp \in Particles : SignGrant(r, v, cp)
  \/ RevokeA
  \/ Tick
  \/ \E w \in Workers, r \in ReqIDs, reqP \in Particles,
        reqSpec \in {<<"ok", BaseCost>>, <<"tampered", TamperedCost>>} :
       InvokeBroker(w, r, reqP, reqSpec[1], reqSpec[2])
  \/ \E r \in ReqIDs : AuthApproveChallenge(r)
  \/ \E r \in ReqIDs : ForgedSelfApprove(r)
  \/ \E w \in Workers : AtomicConsumeAndReserve(w)
  \/ \E w \in Workers : NonAtomicCheck(w)
  \/ \E w \in Workers : NonAtomicCommit(w)
  \/ \E w \in Workers : WorkerRejectAndReset(w)
  \/ \E w \in Workers, to \in BOOLEAN : ProviderCall(w, to)
  \/ \E w \in Workers : DeliverAnswer(w)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Safety invariants *)

OneUsePerRequest ==
  \A r \in ReqIDs : providerCalls[r] <= 1

ParticleBudgetBound ==
  \A p \in Particles : particleSpent[p] <= ParticleBudget

GlobalBudgetBound ==
  globalSpent <= GlobalBudget

RateLimitBound ==
  \A p \in Particles : particleCalls[p] <= RateLimit

NoCrossParticleBilling ==
  ~badCrossParticle

NoTamperedProviderCall ==
  ~badTamperedCall

NoCallWithoutFreshAuthApproval ==
  ~badUnapprovedCall

NoCallOnExpiredApproval ==
  ~badExpiredApproval

NoCallOnExpiredGrant ==
  ~badExpiredGrant

NoAnswerDeliveredToRevokedViewer ==
  ~badRevokedAnswer

-----------------------------------------------------------------------------
(* Nonvacuity cover invariants: MUST be violated in their target baseline configs! *)

CoverParticleBudgetRaceAndDelivery ==
  ~({"answer_delivered", "particle_budget_race_blocked"} \subseteq cover)

CoverGlobalBudgetRaceAndDelivery ==
  ~({"answer_delivered", "global_budget_race_blocked"} \subseteq cover)

CoverRateLimitEnforced ==
  ~({"answer_delivered", "rate_limit_race_blocked"} \subseteq cover)

CoverTimeoutRetryBlocked ==
  ~("timeout_retry_nonce_blocked" \in cover)

CoverRevocationPathsBlocked ==
  ~({"revocation_blocked_challenge", "answer_blocked_by_revocation"} \subseteq cover)

CoverTamperAndCrossParticleBlocked ==
  ~({"tampered_grant_blocked", "cross_particle_broker_blocked"} \subseteq cover)

CoverApprovalAndGrantExpiryBlocked ==
  ~({"expired_approval_blocked", "expired_grant_blocked"} \subseteq cover)

=============================================================================
