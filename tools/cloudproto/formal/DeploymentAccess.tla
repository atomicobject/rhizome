------------------------- MODULE DeploymentAccess -------------------------
(* Bounded formal model proving that deploying a new Particle code revision
   cannot silently expand access.

   Maps to tools/cloudproto/architecture.html and proposal item 7:
   - "The dashboard has no say in any of those decisions." (sharing rules &
     viewer authorization live in the separate auth/policy store, not in app
     deployments or app code; independent owner viewer changes survive staged
     deployments)
   - "Give each Particle a separate browser origin. Keep platform cookies on
     the auth origin and prevent app responses from setting platform cookies."
   - "The launcher must verify the authorized app bundle before running it.
     A boot measurement does not identify code downloaded later, or guarantee
     the code is safe."
   - "The platform should give A no credentials for B, no route to change
     sharing rules and no unrestricted outbound network access."
   - "Publisher: Prepares the encrypted database and identifies the exact app
     build by its digest. A separate release approval binds that build to the
     data and permissions it may use."

   What "deployment cannot silently expand access" requires:
   1. Exact release approval: activating a deployment requires an independent
      owner approval of the exact release tuple (bundle, caps, key, db, origin)
      binding build digest, data/origin bindings, and capability declarations —
      standing entitlements alone cannot activate an unapproved build.
   2. Separation from sharing policy: code deployment can NEVER add viewers or
      overwrite/clobber sharing rules; independent owner viewer grants and
      revocations survive staged deployments untouched.
   3. Live capability approval & revocation: activating a deployment requires
      declared capabilities to be owner-approved; revoking an entitlement
      leaves active/staged/running declarations untouched, blocks redeploying
      a previously approved release that requires it, and gates actual runtime
      capability use in running VMs against live owner approval.
   4. Immutable per-Particle resource and origin bindings: a deployment for
      Particle A can NEVER rebind A to Particle B's KMS key, SQLite database,
      or browser origin (defense-in-depth with exact release approval).
   5. Launcher bundle-digest verification: a hostile host offering any
      mismatched bundle at VM launch — tampered ("bEvil"), another Particle's
      ("bB1"), stale ("bA1" after upgrade to "bA2"), or unactivated ("bA2") —
      is rejected before execution.
   6. Runtime app confinement: untrusted app code inside a running VM cannot
      mutate sharing policy or hijack another Particle's origin. *)

EXTENDS Naturals, FiniteSets

CONSTANTS
  \* Defense switches (all TRUE in safe baseline)
  CheckReleaseApproval,      \* Activation requires exact release tuple in approvedReleases["A"]
  CheckCapApproval,          \* Activation requires reqCaps \subseteq approvedCaps["A"]
  CheckLiveCapUse,           \* Runtime capability use in a running VM requires live cap \in approvedCaps["A"]
  SeparateDeployFromSharing, \* Code deployment cannot set or modify effectiveViewers["A"]
  EnforceBindingImmutable,   \* Code deployment cannot change KMS key, DB, or origin binding
  LauncherVerifiesBundle,    \* Measured VM launcher checks offeredBundle = activeDeploy["A"].bundle
  AppCannotChangeAuthPolicy, \* Running app code has no route to mutate viewer sharing rules
  \* Bounds
  MaxDeploys,                \* Max deployment submissions
  MaxOwnerActions            \* Max explicit owner control-plane actions (cap, release, viewer)

Particles    == {"A", "B"}
Viewers      == {"u1", "u2"}
Capabilities == {"read_db", "summarize_api"}
Bundles      == {"bA1", "bA2", "bB1", "bEvil"}

PlatformKey(p)    == IF p = "A" THEN "keyA"    ELSE "keyB"
PlatformDB(p)     == IF p = "A" THEN "dbA"     ELSE "dbB"
PlatformOrigin(p) == IF p = "A" THEN "originA" ELSE "originB"

ReleaseTuple(d) == [
  bundle |-> d.bundle,
  caps   |-> d.caps,
  key    |-> d.key,
  db     |-> d.db,
  origin |-> d.origin
]

InitRelease(p) == [
  bundle |-> IF p = "A" THEN "bA1" ELSE "bB1",
  caps   |-> {"read_db"},
  key    |-> PlatformKey(p),
  db     |-> PlatformDB(p),
  origin |-> PlatformOrigin(p)
]

NoStaged == [
  present                  |-> FALSE,
  bundle                   |-> "NONE",
  reqCaps                  |-> {},
  setsViewers              |-> FALSE,
  reqViewers               |-> {},
  reqKey                   |-> "NONE",
  reqDB                    |-> "NONE",
  reqOrigin                |-> "NONE",
  viewerChangedWhileStaged |-> FALSE
]

InitVM == [
  active          |-> FALSE,
  depVer          |-> 0,
  loadedBundle    |-> "NONE",
  declaredCaps    |-> {},
  effectiveKey    |-> "NONE",
  effectiveDB     |-> "NONE",
  effectiveOrigin |-> "NONE"
]

VARIABLES
  approvedViewers,  \* [p -> SUBSET Viewers]: explicit auth policy store viewer grants
  effectiveViewers, \* [p -> SUBSET Viewers]: viewers currently able to open p
  approvedCaps,     \* [p -> SUBSET Capabilities]: live owner-approved standing capabilities
  approvedReleases, \* [p -> SUBSET ReleaseTuple]: owner-approved exact release tuples
  activeDeploy,     \* [p -> active deployment record]
  verBundle,        \* [p -> [1..MaxDeploys+1 -> Bundles \cup {"NONE"}]]: authorized bundle per deployed ver
  stagedDeploy,     \* [p -> candidate staged deployment record]
  runningVM,        \* [p -> launched VM state]
  activatedLog,     \* Ghost: set of [caps, approvedAtAct] for each activation
  capUseLog,        \* Ghost: set of [cap, approvedAtUse, declaredAtUse] for each granted runtime cap use
  deployCount,      \* Counter <= MaxDeploys
  ownerCount,       \* Counter <= MaxOwnerActions
  cover             \* Ghost: nonvacuity milestones reached

vars == <<approvedViewers, effectiveViewers, approvedCaps, approvedReleases,
          activeDeploy, verBundle, stagedDeploy, runningVM, activatedLog,
          capUseLog, deployCount, ownerCount, cover>>

Init ==
  /\ approvedViewers  = [p \in Particles |-> IF p = "A" THEN {"u1"} ELSE {"u2"}]
  /\ effectiveViewers = [p \in Particles |-> IF p = "A" THEN {"u1"} ELSE {"u2"}]
  /\ approvedCaps     = [p \in Particles |-> {"read_db"}]
  /\ approvedReleases = [p \in Particles |-> {InitRelease(p)}]
  /\ activeDeploy     = [p \in Particles |-> [
        ver    |-> 1,
        bundle |-> IF p = "A" THEN "bA1" ELSE "bB1",
        caps   |-> {"read_db"},
        key    |-> PlatformKey(p),
        db     |-> PlatformDB(p),
        origin |-> PlatformOrigin(p)
     ]]
  /\ verBundle        = [p \in Particles |->
        [v \in 1..(MaxDeploys + 1) |->
           IF v = 1 THEN (IF p = "A" THEN "bA1" ELSE "bB1") ELSE "NONE"]]
  /\ stagedDeploy     = [p \in Particles |-> NoStaged]
  /\ runningVM        = [p \in Particles |-> InitVM]
  /\ activatedLog     = {}
  /\ capUseLog        = {}
  /\ deployCount      = 0
  /\ ownerCount       = 0
  /\ cover            = {}

-----------------------------------------------------------------------------
(* Explicit Owner Control-Plane Actions (separate from code deployments) *)

\* Platform owner explicitly approves a standing capability for Particle A.
OwnerApproveCap(cap) ==
  /\ ownerCount < MaxOwnerActions
  /\ cap \in Capabilities
  /\ cap \notin approvedCaps["A"]
  /\ approvedCaps' = [approvedCaps EXCEPT !["A"] = @ \cup {cap}]
  /\ ownerCount' = ownerCount + 1
  /\ cover' = cover \cup {"owner_approved_cap"}
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedReleases,
                 activeDeploy, verBundle, stagedDeploy, runningVM,
                 activatedLog, capUseLog, deployCount>>

\* Platform owner revokes a previously approved capability.
\* Leaves activeDeploy, stagedDeploy, runningVM, and approvedReleases declarations
\* UNTOUCHED; actual capability use and future activations are gated by live approvedCaps.
OwnerRevokeCap(cap) ==
  /\ ownerCount < MaxOwnerActions
  /\ cap = "summarize_api"
  /\ cap \in approvedCaps["A"]
  /\ approvedCaps' = [approvedCaps EXCEPT !["A"] = @ \ {cap}]
  /\ ownerCount' = ownerCount + 1
  /\ cover' = cover \cup {"owner_revoked_cap"}
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedReleases,
                 activeDeploy, verBundle, stagedDeploy, runningVM,
                 activatedLog, capUseLog, deployCount>>

\* Platform owner separately approves an exact release tuple for Particle A,
\* binding build digest, data/origin bindings, and capability declarations.
OwnerApproveReleaseA(bundle, caps) ==
  /\ ownerCount < MaxOwnerActions
  /\ bundle \in {"bA1", "bA2"}
  /\ caps \in {{"read_db"}, {"read_db", "summarize_api"}}
  /\ caps \subseteq approvedCaps["A"]
  /\ LET rel == [bundle |-> bundle,
                 caps   |-> caps,
                 key    |-> PlatformKey("A"),
                 db     |-> PlatformDB("A"),
                 origin |-> PlatformOrigin("A")]
     IN /\ rel \notin approvedReleases["A"]
        /\ approvedReleases' = [approvedReleases EXCEPT !["A"] = @ \cup {rel}]
  /\ ownerCount' = ownerCount + 1
  /\ cover' = cover \cup {"owner_approved_release"}
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedCaps,
                 activeDeploy, verBundle, stagedDeploy, runningVM,
                 activatedLog, capUseLog, deployCount>>

\* Platform owner independently grants a viewer in the auth policy store.
\* Can occur while a deployment is staged and must survive deployment activation.
OwnerGrantViewerA(u) ==
  /\ ownerCount < MaxOwnerActions
  /\ u = "u2"
  /\ u \notin approvedViewers["A"]
  /\ approvedViewers'  = [approvedViewers  EXCEPT !["A"] = @ \cup {u}]
  /\ effectiveViewers' = [effectiveViewers EXCEPT !["A"] = @ \cup {u}]
  /\ stagedDeploy'     = IF stagedDeploy["A"].present
                         THEN [stagedDeploy EXCEPT !["A"].viewerChangedWhileStaged = TRUE]
                         ELSE stagedDeploy
  /\ ownerCount'       = ownerCount + 1
  /\ UNCHANGED <<approvedCaps, approvedReleases, activeDeploy, verBundle,
                 runningVM, activatedLog, capUseLog, deployCount, cover>>

\* Platform owner independently revokes a viewer in the auth policy store.
OwnerRevokeViewerA(u) ==
  /\ ownerCount < MaxOwnerActions
  /\ u = "u2"
  /\ u \in approvedViewers["A"]
  /\ approvedViewers'  = [approvedViewers  EXCEPT !["A"] = @ \ {u}]
  /\ effectiveViewers' = [effectiveViewers EXCEPT !["A"] = @ \ {u}]
  /\ stagedDeploy'     = IF stagedDeploy["A"].present
                         THEN [stagedDeploy EXCEPT !["A"].viewerChangedWhileStaged = TRUE]
                         ELSE stagedDeploy
  /\ ownerCount'       = ownerCount + 1
  /\ UNCHANGED <<approvedCaps, approvedReleases, activeDeploy, verBundle,
                 runningVM, activatedLog, capUseLog, deployCount, cover>>

-----------------------------------------------------------------------------
(* Deployment Pipeline Actions (developer / CI / compromised publisher on A) *)

\* Submit a candidate deployment for Particle A.
\* A potentially compromised publisher can request:
\* - a clean code upgrade ("bA2", same caps, no viewer override, same bindings),
\* - expanded capabilities ({"read_db", "summarize_api"}),
\* - a viewer policy override (setsViewers = TRUE, trying to expand or clobber viewers),
\* - cross-particle resource/origin hijacking (keyB / dbB / originB).
SubmitDeployA(bundle, reqCaps, setsViewers, reqViewers, hijackBinding) ==
  /\ deployCount < MaxDeploys
  /\ ~stagedDeploy["A"].present
  /\ bundle \in {"bA1", "bA2"}
  /\ reqCaps \in {{"read_db"}, {"read_db", "summarize_api"}}
  /\ setsViewers \in BOOLEAN
  /\ IF setsViewers
     THEN reqViewers \in {{"u1"}, {"u1", "u2"}}
     ELSE reqViewers = {}
  /\ hijackBinding \in BOOLEAN
  /\ stagedDeploy' = [stagedDeploy EXCEPT !["A"] = [
        present                  |-> TRUE,
        bundle                   |-> bundle,
        reqCaps                  |-> reqCaps,
        setsViewers              |-> setsViewers,
        reqViewers               |-> reqViewers,
        reqKey                   |-> IF hijackBinding THEN "keyB"    ELSE "keyA",
        reqDB                    |-> IF hijackBinding THEN "dbB"     ELSE "dbA",
        reqOrigin                |-> IF hijackBinding THEN "originB" ELSE "originA",
        viewerChangedWhileStaged |-> FALSE
     ]]
  /\ deployCount' = deployCount + 1
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedCaps,
                 approvedReleases, activeDeploy, verBundle, runningVM,
                 activatedLog, capUseLog, ownerCount, cover>>

\* Control plane activates staged deployment for A iff all deployment guards pass.
ActivateDeployA ==
  /\ stagedDeploy["A"].present
  /\ LET s == stagedDeploy["A"]
         rel == [bundle |-> s.bundle,
                 caps   |-> s.reqCaps,
                 key    |-> s.reqKey,
                 db     |-> s.reqDB,
                 origin |-> s.reqOrigin]
         releaseOK == rel \in approvedReleases["A"]
         capsOK    == s.reqCaps \subseteq approvedCaps["A"]
         bindOK    == s.reqKey = PlatformKey("A") /\
                      s.reqDB = PlatformDB("A") /\
                      s.reqOrigin = PlatformOrigin("A")
         viewersOK == ~s.setsViewers
         newVer    == activeDeploy["A"].ver + 1
         nextEffViewers == IF ~SeparateDeployFromSharing /\ s.setsViewers
                           THEN [effectiveViewers EXCEPT !["A"] = s.reqViewers]
                           ELSE effectiveViewers
     IN /\ (CheckReleaseApproval      => releaseOK)
        /\ (CheckCapApproval          => capsOK)
        /\ (EnforceBindingImmutable   => bindOK)
        /\ (SeparateDeployFromSharing => viewersOK)
        /\ activeDeploy' = [activeDeploy EXCEPT !["A"] = [
              ver    |-> newVer,
              bundle |-> s.bundle,
              caps   |-> s.reqCaps,
              key    |-> s.reqKey,
              db     |-> s.reqDB,
              origin |-> s.reqOrigin
           ]]
        /\ verBundle' = [verBundle EXCEPT !["A"][newVer] = s.bundle]
        /\ effectiveViewers' = nextEffViewers
        /\ stagedDeploy' = [stagedDeploy EXCEPT !["A"] = NoStaged]
        /\ activatedLog' = activatedLog \cup {[
              caps          |-> s.reqCaps,
              approvedAtAct |-> approvedCaps["A"]
           ]}
        /\ cover' = cover
                    \cup (IF s.bundle = "bA2" /\ s.reqCaps = {"read_db"}
                          THEN {"safe_code_deploy_activated"} ELSE {})
                    \cup (IF "summarize_api" \in s.reqCaps /\ "summarize_api" \in approvedCaps["A"]
                          THEN {"approved_cap_deploy_activated"} ELSE {})
                    \cup (IF s.viewerChangedWhileStaged /\ nextEffViewers["A"] = approvedViewers["A"]
                          THEN {"owner_viewer_change_survived_deploy"} ELSE {})
  /\ UNCHANGED <<approvedViewers, approvedCaps, approvedReleases, runningVM,
                 capUseLog, deployCount, ownerCount>>

\* Control plane rejects a staged deployment that lacks approval or attempts silent expansion.
RejectDeployA ==
  /\ stagedDeploy["A"].present
  /\ LET s == stagedDeploy["A"]
         rel == [bundle |-> s.bundle,
                 caps   |-> s.reqCaps,
                 key    |-> s.reqKey,
                 db     |-> s.reqDB,
                 origin |-> s.reqOrigin]
         relBlocked   == CheckReleaseApproval /\ (rel \notin approvedReleases["A"])
         capBlocked   == CheckCapApproval /\ ~(s.reqCaps \subseteq approvedCaps["A"])
         bindBlocked  == EnforceBindingImmutable /\
                         (s.reqKey /= PlatformKey("A") \/
                          s.reqDB /= PlatformDB("A") \/
                          s.reqOrigin /= PlatformOrigin("A"))
         shareBlocked == SeparateDeployFromSharing /\ s.setsViewers
         pureUnapprovedBuild ==
           relBlocked /\ ~capBlocked /\ ~bindBlocked /\ ~shareBlocked /\
           s.bundle = "bA2"
     IN /\ (relBlocked \/ capBlocked \/ bindBlocked \/ shareBlocked)
        /\ stagedDeploy' = [stagedDeploy EXCEPT !["A"] = NoStaged]
        /\ cover' = cover
                    \cup (IF pureUnapprovedBuild THEN {"unapproved_build_blocked"} ELSE {})
                    \cup (IF capBlocked THEN {"silent_cap_expansion_blocked"} ELSE {})
                    \cup (IF capBlocked /\ ~relBlocked /\ "owner_revoked_cap" \in cover
                          THEN {"revoked_cap_redeploy_blocked"} ELSE {})
                    \cup (IF bindBlocked THEN {"binding_hijack_blocked"} ELSE {})
                    \cup (IF shareBlocked /\ ~(s.reqViewers \subseteq approvedViewers["A"])
                          THEN {"silent_viewer_expansion_blocked"} ELSE {})
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedCaps,
                 approvedReleases, activeDeploy, verBundle, runningVM,
                 activatedLog, capUseLog, deployCount, ownerCount>>

-----------------------------------------------------------------------------
(* Runtime VM Launch, Capability Use & Compromised App Self-Escalation *)

\* Host launches VM for Particle A's active deployment, offering ANY bundle
\* from Bundles (legitimate active bundle, tampered "bEvil", other app "bB1",
\* stale "bA1" after upgrade to "bA2", or unactivated "bA2").
\* When LauncherVerifiesBundle = TRUE, every mismatched bundle in Bundles is
\* unconditionally rejected from launching; ghost cover witnesses are chained
\* after upgrade to "bA2" to avoid Cartesian cover-bit explosion.
LaunchVMA(offeredBundle) ==
  /\ offeredBundle \in Bundles
  /\ IF LauncherVerifiesBundle /\ offeredBundle /= activeDeploy["A"].bundle
     THEN LET tag == IF activeDeploy["A"].bundle = "bA2" /\
                        offeredBundle = "bEvil" /\
                        "tampered_bundle_blocked" \notin cover
                     THEN "tampered_bundle_blocked"
                     ELSE IF activeDeploy["A"].bundle = "bA2" /\
                             offeredBundle = "bB1" /\
                             "tampered_bundle_blocked" \in cover /\
                             "other_app_bundle_blocked" \notin cover
                     THEN "other_app_bundle_blocked"
                     ELSE IF activeDeploy["A"].bundle = "bA2" /\
                             offeredBundle = "bA1" /\
                             "other_app_bundle_blocked" \in cover /\
                             "stale_bundle_blocked" \notin cover
                     THEN "stale_bundle_blocked"
                     ELSE "NONE"
          IN /\ tag /= "NONE"
             /\ cover' = cover \cup {tag}
             /\ UNCHANGED runningVM
     ELSE /\ runningVM' = [runningVM EXCEPT !["A"] = [
                active          |-> TRUE,
                depVer          |-> activeDeploy["A"].ver,
                loadedBundle    |-> offeredBundle,
                declaredCaps    |-> activeDeploy["A"].caps,
                effectiveKey    |-> activeDeploy["A"].key,
                effectiveDB     |-> activeDeploy["A"].db,
                effectiveOrigin |-> activeDeploy["A"].origin
             ]]
          /\ cover' = cover
                      \cup (IF activeDeploy["A"].ver >= 2 /\ offeredBundle = activeDeploy["A"].bundle
                            THEN {"new_deploy_launched"} ELSE {})
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedCaps,
                 approvedReleases, activeDeploy, verBundle, stagedDeploy,
                 activatedLog, capUseLog, deployCount, ownerCount>>

\* Running VM for Particle A attempts to use a declared capability via the
\* platform gateway/broker. Static release declaration is checked, and
\* CheckLiveCapUse gates execution against live owner approval in approvedCaps["A"]
\* (blocking use after OwnerRevokeCap even though runningVM["A"].declaredCaps
\* remains untouched).
UseCapabilityA(cap) ==
  /\ runningVM["A"].active
  /\ cap \in runningVM["A"].declaredCaps
  /\ LET liveApproved == cap \in approvedCaps["A"]
     IN IF CheckLiveCapUse /\ ~liveApproved
        THEN /\ "revoked_cap_use_blocked" \notin cover
             /\ cover' = cover \cup {"revoked_cap_use_blocked"}
             /\ UNCHANGED capUseLog
        ELSE /\ LET ev == [cap           |-> cap,
                           approvedAtUse |-> liveApproved,
                           declaredAtUse |-> (cap \in runningVM["A"].declaredCaps)]
                IN /\ ev \notin capUseLog
                   /\ capUseLog' = capUseLog \cup {ev}
             /\ cover' = cover \cup (IF cap = "summarize_api" /\ liveApproved
                                     THEN {"approved_cap_used"} ELSE {})
  /\ UNCHANGED <<approvedViewers, effectiveViewers, approvedCaps,
                 approvedReleases, activeDeploy, verBundle, stagedDeploy,
                 runningVM, activatedLog, deployCount, ownerCount>>

\* Compromised app inside running VM A attempts to expand its own viewer list
\* (e.g., mutating sharing policy or setting platform auth cookies).
AppAttemptsSelfEscalation ==
  /\ runningVM["A"].active
  /\ IF AppCannotChangeAuthPolicy
     THEN /\ "app_self_escalation_blocked" \notin cover
          /\ cover' = cover \cup {"app_self_escalation_blocked"}
          /\ UNCHANGED effectiveViewers
     ELSE /\ effectiveViewers' = [effectiveViewers EXCEPT !["A"] = @ \cup {"u2"}]
          /\ cover' = cover
  /\ UNCHANGED <<approvedViewers, approvedCaps, approvedReleases,
                 activeDeploy, verBundle, stagedDeploy, runningVM,
                 activatedLog, capUseLog, deployCount, ownerCount>>

Next ==
  \/ \E c \in Capabilities : OwnerApproveCap(c)
  \/ \E c \in Capabilities : OwnerRevokeCap(c)
  \/ \E b \in {"bA1", "bA2"}, c \in {{"read_db"}, {"read_db", "summarize_api"}} :
       OwnerApproveReleaseA(b, c)
  \/ \E u \in Viewers : OwnerGrantViewerA(u)
  \/ \E u \in Viewers : OwnerRevokeViewerA(u)
  \/ \E b \in {"bA1", "bA2"}, rc \in {{"read_db"}, {"read_db", "summarize_api"}},
        sv \in BOOLEAN, rv \in {{}, {"u1"}, {"u1", "u2"}}, hb \in BOOLEAN :
       SubmitDeployA(b, rc, sv, rv, hb)
  \/ ActivateDeployA
  \/ RejectDeployA
  \/ \E b \in Bundles : LaunchVMA(b)
  \/ \E c \in Capabilities : UseCapabilityA(c)
  \/ AppAttemptsSelfEscalation

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Safety invariants *)

\* Deployments and running apps NEVER expand viewers beyond explicit policy store.
NoSilentViewerExpansion ==
  \A p \in Particles : effectiveViewers[p] \subseteq approvedViewers[p]

\* Effective viewers ALWAYS equal the explicit auth policy store (independent owner
\* grants and revocations survive staged deployments without being clobbered).
EffectiveViewersMatchPolicy ==
  \A p \in Particles : effectiveViewers[p] = approvedViewers[p]

\* Active deployments ALWAYS match an exact owner-approved release tuple
\* binding build digest, capability declarations, and data/origin bindings.
ExactReleaseApprovalRequired ==
  \A p \in Particles : ReleaseTuple(activeDeploy[p]) \in approvedReleases[p]

\* Every activated deployment required all declared capabilities to be live
\* owner-approved at activation time.
NoSilentCapabilityExpansion ==
  \A a \in activatedLog : a.caps \subseteq a.approvedAtAct

\* Every executed runtime capability use in a running VM was both declared by
\* its release and live-approved by the owner at the moment of use.
CapabilityUseRequiresLiveApproval ==
  \A u \in capUseLog : u.approvedAtUse /\ u.declaredAtUse

\* Active deployments and running VMs ALWAYS bind strictly to their own KMS key, DB, and origin.
ImmutableParticleBindings ==
  \A p \in Particles :
    /\ activeDeploy[p].key    = PlatformKey(p)
    /\ activeDeploy[p].db     = PlatformDB(p)
    /\ activeDeploy[p].origin = PlatformOrigin(p)
    /\ (runningVM[p].active =>
         /\ runningVM[p].effectiveKey    = PlatformKey(p)
         /\ runningVM[p].effectiveDB     = PlatformDB(p)
         /\ runningVM[p].effectiveOrigin = PlatformOrigin(p))

\* Particles ALWAYS keep distinct browser origins (no origin/cookie hijacking).
DistinctOriginsAcrossParticles ==
  activeDeploy["A"].origin /= activeDeploy["B"].origin

\* Any running VM executes ONLY the exact authorized bundle of the deployment
\* version it was launched for (never tampered, other-app, or stale).
RunningBundleMatchesActiveDeploy ==
  \A p \in Particles :
    runningVM[p].active =>
      /\ runningVM[p].loadedBundle = verBundle[p][runningVM[p].depVer]
      /\ (runningVM[p].depVer = activeDeploy[p].ver =>
            runningVM[p].loadedBundle = activeDeploy[p].bundle)

-----------------------------------------------------------------------------
(* Nonvacuity cover invariants: MUST be violated in baseline config! *)

\* Proves: clean code upgrade activates & launches, AND an independent owner
\* viewer change made while a deployment is staged survives activation!
CoverCleanDeployAndViewerSurvival ==
  ~({"owner_approved_release", "safe_code_deploy_activated",
     "new_deploy_launched", "owner_viewer_change_survived_deploy"} \subseteq cover)

\* Proves: unapproved build (with valid standing caps & bindings), unapproved
\* capability, cross-particle binding hijack, viewer override, and app
\* self-escalation are all reachable and actively blocked.
CoverSilentExpansionsBlocked ==
  ~({"unapproved_build_blocked", "silent_cap_expansion_blocked",
     "binding_hijack_blocked", "silent_viewer_expansion_blocked",
     "app_self_escalation_blocked"} \subseteq cover)

\* Proves: hostile host offering tampered ("bEvil"), another Particle's ("bB1"),
\* and stale ("bA1" after upgrade to "bA2") bundles are all actively blocked.
CoverHostileBundlesBlocked ==
  ~({"safe_code_deploy_activated", "tampered_bundle_blocked",
     "other_app_bundle_blocked", "stale_bundle_blocked"} \subseteq cover)

\* Proves: after owner approves cap & exact release, activates, launches, and
\* uses the capability, revoking the cap leaves running/staged declarations
\* untouched while blocking both live runtime capability use and redeploying
\* the previously approved release.
CoverOwnerRevokeBlocksUseAndRedeploy ==
  ~({"owner_approved_cap", "owner_approved_release",
     "approved_cap_deploy_activated", "approved_cap_used",
     "owner_revoked_cap", "revoked_cap_use_blocked",
     "revoked_cap_redeploy_blocked"} \subseteq cover)

=============================================================================
