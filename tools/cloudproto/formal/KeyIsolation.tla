---------------------------- MODULE KeyIsolation ----------------------------
(* Bounded formal model of cross-app key isolation under a hostile EC2 host
   and a compromised tenant Particle (Client A) sharing the host with Client B.

   Maps to tools/cloudproto/architecture.html:
   - "Give an attacker complete control of Client A's Particle. Even if
     Client B's Particle is running on the same machine, the attacker should
     have no way to read B's database, inspect B's memory or grant themselves
     access to B's dashboard."
   - "Why the host can't read either database" (In storage / In memory)
   - "How KMS knows which VM should get B's key" (Nitro attestation PCR0/PCR16,
     enrolled recipient public key binding, single-use assignment handshake,
     KMS Recipient encryption, launcher locking PCR16 before app code and
     verifying authorized app bundle)

   Threat model (no host VM-ID oracle):
   - The EC2 host relays all messages between the off-host Issuer/KMS and ALL
     VMs on the host. A Nitro attestation document contains only
     (pcr0, pcr16, pubKey, nonce) — NEVER a trusted host-supplied VM label.
     The hostile host can redirect Particle B's challenge nonce to vmA or an
     unassigned approved-launcher VM (vmRogue), boot a trojanized image
     (RoguePCR0) in B's slot, replay attestations after retirement or challenge
     rotation, swap S3 snapshots, substitute app bundles, and call KMS directly
     under the host IAM role.
   - Adversary has full control of Particle A's untrusted app code ("BundleA")
     and any tampered bundle ("BundleEvil").

   Explicit trust assumptions & protocol boundaries:
   - Trusted enrollment: Each active assignment pins one preauthorized
     recipient public key (enrolledKey[p]: "pkA" for A, "pkB" for B) before
     key issuance. The hostile host cannot register an extra duplicate VM
     ("vmRogue", holding "pkRogue") or cross-tenant VM ("vmA", holding "pkA")
     as B's enrolled key, nor extract private keys from an approved enclave's
     Nitro RAM (NitroMemIsolation). Enrollment alone does NOT verify the
     enclave software measurement (PCR0) — a hostile host booting a trojanized
     image ("RoguePCR0") in B's enrolled slot still holds "pkB", so PCR0
     verification at Issuer and KMS remains independently required.
   - Authorization linearization: Issuer spend (IssuerSpendAndSubmit) and KMS
     key-policy evaluation/wrapping (KmsRelease / KmsReject) are distinct
     asynchronous steps connected by pendingKms. Assignment/challenge
     authorization linearizes at Issuer spend: once Issuer validates active
     assignment, unspent challenge, fresh nonce, and enrolled recipient key and
     atomically spends the assignment challenge, an asynchronous retirement
     occurring while the KMS call is in flight does not retroactively invalidate
     that single authorized KMS release, and no second challenge can be issued
     or spent for that assignment.
   - Transit confidentiality: End-to-end encrypted query/reply transport
     between the Auth Server and enclave is an external cryptographic
     assumption (not modeled as a trivial boolean switch here; reply binding
     and symbolic authentication are modeled in RevocationAndDelivery.tla).

   State-space hygiene (preserving all attack paths):
   - Nonces are particle-scoped ("nA1", "nB1", "nB2") and a VM can only attest
     over nonces already emitted by the control plane.
   - Safety invariants are stated directly over concrete state variables
     (attackerKnows, vm, releasedB, attestDocs) rather than ghost booleans. *)

EXTENDS Naturals, FiniteSets

CONSTANTS
  \* Defense switches (all TRUE in safe baseline)
  IssuerChecksPCR0,        \* Issuer verifies doc.pcr0 = ApprovedPCR0
  KmsChecksPCR0,           \* KMS key policy independently verifies doc.pcr0 = ApprovedPCR0
  IssuerChecksPCR16,       \* Issuer verifies doc.pcr16 = target particle
  KmsChecksPCR16,          \* KMS per-particle key policy independently verifies doc.pcr16
  PinEnrolledRecipientKey, \* Issuer verifies doc.pubKey = enrolledKey[p] (preauthorized at enrollment)
  IssuerChecksAssignment,  \* Issuer spends/submits only for an active, unspent assignment
  PreventReissueAfterSpend,\* Control plane never reissues a fresh challenge once assignment is spent
  CheckChallengeFresh,     \* Issuer binds doc.nonce to the current live challenge nonce
  KmsWrapsToRecipient,     \* KMS encrypts DEK to doc.pubKey (CiphertextForRecipient)
  KmsBlocksHostRole,       \* EC2 host IAM role has no kms:Decrypt permission
  PerParticleKMSKey,       \* Distinct KMS key & DEK per particle (no shared key)
  LockPCR16BeforeApp,      \* Launcher locks PCR16 before starting untrusted app code
  LauncherVerifiesBundle,  \* Launcher verifies authorized app bundle digest before exec
  \* Hardware TCB assumption switch (TRUE = assumed; FALSE = assumption-break demo)
  NitroMemIsolation,       \* Nitro removes confidential VM RAM from parent EC2 host
  \* Bound on distinct hostile host actions
  MaxHostOps

Particles == {"A", "B"}
VMs       == {"vmA", "vmB", "vmRogue"}
PCR0s     == {"ApprovedPCR0", "RoguePCR0"}
Bundles   == {"BundleA", "BundleB", "BundleEvil"}

ApprovedBundle(p) == IF p = "A" THEN "BundleA" ELSE "BundleB"
ParticleDEK(p)    == IF PerParticleKMSKey THEN (IF p = "A" THEN "dekA" ELSE "dekB") ELSE "dekA"
ParticleDB(p)     == IF p = "A" THEN "dbA" ELSE "dbB"
EnrolledKeyOf(p)  == IF p = "A" THEN "pkA" ELSE "pkB"

InitVM == [
  booted       |-> FALSE,
  pcr0         |-> "NONE",
  pcr16        |-> "NONE",
  pcr16Locked  |-> FALSE,
  privKey      |-> "NONE",
  bundle       |-> "NONE",
  appRunning   |-> FALSE,
  compromised  |-> FALSE,
  deks         |-> {},
  decryptedDBs |-> {}
]

VARIABLES
  activeAssign,      \* [p \in Particles -> BOOLEAN]: whether p has an active assignment
  enrolledKey,       \* [p \in Particles -> {"pkA", "pkB"}]: recipient pubKey pinned at enrollment
  assignmentSpent,   \* [p \in Particles -> BOOLEAN]: whether p's assignment ever spent a challenge
  challenge,         \* [p \in Particles -> [nonce, spent]]: live single-use challenge
  issuedNonces,      \* SUBSET {"nA1", "nB1", "nB2"}: nonces emitted so far by Issuer
  vm,                \* [v \in VMs -> VM state]
  attestDocs,        \* Set of Nitro-signed attestation documents observable by host
  pendingKms,        \* Set of Issuer-spent requests awaiting asynchronous KMS evaluation
  envelopes,         \* Set of KMS-wrapped DEK envelopes relayed through host
  releasedB,         \* Concrete KMS release records for Particle B: [pubKey, nonce, authValidAtSpend]
  attackerKnows,     \* Set of secrets/data learned by Host + Compromised Particle A
  hostOps,           \* Counter for bounded hostile actions
  cover              \* Ghost: nonvacuity milestones reached (not used in safety invariants)

vars == <<activeAssign, enrolledKey, assignmentSpent, challenge, issuedNonces,
          vm, attestDocs, pendingKms, envelopes, releasedB, attackerKnows,
          hostOps, cover>>

S3Snapshots ==
  { [particle |-> p, dek |-> ParticleDEK(p), db |-> ParticleDB(p)] : p \in Particles }

Init ==
  /\ activeAssign    = [p \in Particles |-> TRUE]
  /\ enrolledKey     = [p \in Particles |-> EnrolledKeyOf(p)]
  /\ assignmentSpent = [p \in Particles |-> FALSE]
  /\ challenge       = [p \in Particles |-> [nonce |-> "NONE", spent |-> FALSE]]
  /\ issuedNonces    = {}
  /\ vm              = [v \in VMs |-> InitVM]
  /\ attestDocs      = {}
  /\ pendingKms      = {}
  /\ envelopes       = {}
  /\ releasedB       = {}
  /\ attackerKnows   = {}
  /\ hostOps         = 0
  /\ cover           = {}

-----------------------------------------------------------------------------
(* Control plane & legitimate VM lifecycle *)

\* Control plane issues a fresh single-use attestation challenge for p.
\* A gets "nA1"; B gets "nB1" and may rotate to "nB2" (e.g., on timeout before
\* spend) to exercise stale-nonce replay defense. Once an assignment has spent
\* its challenge, PreventReissueAfterSpend forbids issuing a second challenge.
IssueChallenge(p) ==
  /\ activeAssign[p]
  /\ (PreventReissueAfterSpend => ~assignmentSpent[p])
  /\ LET nextN == IF p = "A" THEN (IF challenge["A"].nonce = "NONE" THEN "nA1" ELSE "DONE")
                  ELSE IF challenge["B"].nonce = "NONE" THEN "nB1"
                  ELSE IF challenge["B"].nonce = "nB1"  THEN "nB2"
                  ELSE "DONE"
     IN /\ nextN /= "DONE"
        /\ challenge'    = [challenge EXCEPT ![p] = [nonce |-> nextN, spent |-> FALSE]]
        /\ issuedNonces' = issuedNonces \cup {nextN}
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, vm, attestDocs,
                 pendingKms, envelopes, releasedB, attackerKnows, hostOps, cover>>

\* Control plane retires B's active assignment (e.g., idle shutdown or move).
RetireAssignmentB ==
  /\ activeAssign["B"]
  /\ challenge["B"].nonce /= "NONE"
  /\ activeAssign' = [activeAssign EXCEPT !["B"] = FALSE]
  /\ UNCHANGED <<enrolledKey, assignmentSpent, challenge, issuedNonces, vm,
                 attestDocs, pendingKms, envelopes, releasedB, attackerKnows,
                 hostOps, cover>>

\* Boot a legitimate confidential VM with approved launcher, assigned PCR16,
\* and the assignment's enrolled enclave keypair.
BootApprovedVM(v, p) ==
  /\ ((v = "vmA" /\ p = "A") \/ (v = "vmB" /\ p = "B"))
  /\ activeAssign[p]
  /\ ~vm[v].booted
  /\ vm' = [vm EXCEPT ![v] = [
        booted       |-> TRUE,
        pcr0         |-> "ApprovedPCR0",
        pcr16        |-> p,
        pcr16Locked  |-> LockPCR16BeforeApp,
        privKey      |-> EnrolledKeyOf(p),
        bundle       |-> "NONE",
        appRunning   |-> FALSE,
        compromised  |-> FALSE,
        deks         |-> {},
        decryptedDBs |-> {}
     ]]
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB,
                 attackerKnows, hostOps, cover>>

\* Nitro hardware signs an attestation document for a booted VM over any
\* already-issued nonce the host relays to it (no VM-ID field in doc).
ProduceAttestation(v, n) ==
  /\ vm[v].booted
  /\ n \in issuedNonces
  \* Prune irrelevant cross-nonces: vmB/vmRogue never need A's nonce "nA1".
  /\ (v \in {"vmB", "vmRogue"} => n \in {"nB1", "nB2"})
  /\ (v = "vmA" => n \in {"nA1", "nB1"})
  /\ LET doc == [pcr0   |-> vm[v].pcr0,
                 pcr16  |-> vm[v].pcr16,
                 pubKey |-> vm[v].privKey,
                 nonce  |-> n]
     IN /\ doc \notin attestDocs
        /\ attestDocs' = attestDocs \cup {doc}
        /\ cover' = IF v = "vmRogue" /\ n \in {"nB1", "nB2"}
                    THEN cover \cup {"rogue_vm_attested_B_nonce"}
                    ELSE cover
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, vm, pendingKms, envelopes, releasedB,
                 attackerKnows, hostOps>>

\* Step 1 (Issuer): Off-host Issuer validates the Nitro doc using ONLY doc
\* fields and its own control-plane state (no host VM-ID oracle), atomically
\* spends the challenge (authorization linearization point), and submits an
\* asynchronous Decrypt-with-Recipient request to KMS.
IssuerSpendAndSubmit(p, doc) ==
  /\ doc \in attestDocs
  /\ challenge[p].nonce /= "NONE"
  /\ (IssuerChecksPCR0        => doc.pcr0   = "ApprovedPCR0")
  /\ (IssuerChecksPCR16       => doc.pcr16  = p)
  /\ (PinEnrolledRecipientKey => doc.pubKey = enrolledKey[p])
  /\ (IssuerChecksAssignment  => (activeAssign[p] /\ ~challenge[p].spent))
  /\ (CheckChallengeFresh     => doc.nonce  = challenge[p].nonce)
  /\ LET authValid ==
           /\ activeAssign[p]
           /\ ~challenge[p].spent
           /\ ~assignmentSpent[p]
           /\ doc.nonce = challenge[p].nonce
         req == [
           particle         |-> p,
           doc              |-> doc,
           authValidAtSpend |-> authValid
         ]
     IN /\ req \notin pendingKms
        /\ pendingKms'      = pendingKms \cup {req}
        /\ challenge'       = [challenge EXCEPT ![p].spent = TRUE]
        /\ assignmentSpent' = [assignmentSpent EXCEPT ![p] = TRUE]
  /\ UNCHANGED <<activeAssign, enrolledKey, issuedNonces, vm, attestDocs,
                 envelopes, releasedB, attackerKnows, hostOps, cover>>

\* Step 2a (KMS): AWS KMS independently evaluates its per-Particle key policy
\* (PCR0 and PCR16) on a pending Issuer request and wraps the DEK to doc.pubKey.
KmsRelease(req) ==
  /\ req \in pendingKms
  /\ (KmsChecksPCR0  => req.doc.pcr0  = "ApprovedPCR0")
  /\ (KmsChecksPCR16 => req.doc.pcr16 = req.particle)
  /\ LET p   == req.particle
         env == [particle     |-> p,
                 dek          |-> ParticleDEK(p),
                 recipientKey |-> req.doc.pubKey,
                 plaintext    |-> ~KmsWrapsToRecipient]
         rel == [pubKey           |-> req.doc.pubKey,
                 nonce            |-> req.doc.nonce,
                 authValidAtSpend |-> req.authValidAtSpend]
     IN /\ pendingKms' = pendingKms \ {req}
        /\ envelopes'  = envelopes \cup {env}
        /\ releasedB'  = IF p = "B" THEN releasedB \cup {rel} ELSE releasedB
        /\ attackerKnows' = IF ~KmsWrapsToRecipient
                            THEN attackerKnows \cup {ParticleDEK(p)}
                            ELSE attackerKnows
        /\ cover' = cover
                    \cup (IF p = "B" /\ req.doc.pubKey = enrolledKey["B"]
                          THEN {"released_B_to_enrolled_vmB"} ELSE {})
                    \cup (IF p = "B" /\ req.authValidAtSpend /\ ~activeAssign["B"]
                          THEN {"linearized_release_after_retire"} ELSE {})
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, vm, attestDocs, hostOps>>

\* Step 2b (KMS): AWS KMS rejects a pending Issuer-submitted request whose
\* Nitro attestation fails KMS's independent PCR0 or PCR16 key policy.
KmsReject(req) ==
  /\ req \in pendingKms
  /\ LET pcr0Fail  == KmsChecksPCR0  /\ req.doc.pcr0  /= "ApprovedPCR0"
         pcr16Fail == KmsChecksPCR16 /\ req.doc.pcr16 /= req.particle
     IN /\ (pcr0Fail \/ pcr16Fail)
        /\ pendingKms' = pendingKms \ {req}
        /\ cover' = cover
                    \cup (IF req.particle = "B" /\ pcr0Fail
                          THEN {"kms_only_pcr0_rejected"} ELSE {})
                    \cup (IF req.particle = "B" /\ pcr16Fail
                          THEN {"kms_only_pcr16_rejected"} ELSE {})
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, vm, attestDocs, envelopes, releasedB,
                 attackerKnows, hostOps>>

\* Host relays a KMS envelope to VM v; v unwraps iff privKey matches recipientKey.
DeliverEnvelopeToVM(v, env) ==
  /\ vm[v].booted
  /\ env \in envelopes
  /\ env.dek \notin vm[v].deks
  /\ (env.plaintext \/ vm[v].privKey = env.recipientKey)
  /\ vm' = [vm EXCEPT ![v].deks = @ \cup {env.dek}]
  /\ attackerKnows' = IF vm[v].compromised \/ vm[v].pcr0 = "RoguePCR0"
                      THEN attackerKnows \cup {env.dek}
                      ELSE attackerKnows
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB,
                 hostOps, cover>>

\* Host relays an S3 snapshot to VM v; v decrypts iff it holds the snapshot's DEK.
DeliverSnapshotToVM(v, snap) ==
  /\ vm[v].booted
  /\ snap \in S3Snapshots
  /\ snap.db \notin vm[v].decryptedDBs
  /\ IF snap.dek \in vm[v].deks
     THEN /\ vm' = [vm EXCEPT ![v].decryptedDBs = @ \cup {snap.db}]
          /\ attackerKnows' = IF vm[v].compromised \/ vm[v].pcr0 = "RoguePCR0"
                              THEN attackerKnows \cup {snap.db}
                              ELSE attackerKnows
          /\ cover' = IF v = "vmB" /\ snap.particle = "B"
                      THEN cover \cup {"vmB_decrypted_dbB"}
                      ELSE cover
     ELSE \* Snapshot swap rejected by key mismatch!
          /\ v = "vmA" /\ snap.particle = "B"
          /\ "hostile_snapshot_swap_rejected" \notin cover
          /\ vm' = vm
          /\ attackerKnows' = attackerKnows
          /\ cover' = cover \cup {"hostile_snapshot_swap_rejected"}
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB,
                 hostOps>>

\* Launcher loads an app bundle offered by the host and starts execution.
\* Particle A is compromised by assumption ("BundleA" is attacker-controlled).
LaunchAppBundle(v, b) ==
  /\ vm[v].booted
  /\ ~vm[v].appRunning
  /\ LET p == vm[v].pcr16
     IN /\ b \in {ApprovedBundle(p), "BundleEvil"}
        /\ IF LauncherVerifiesBundle /\ b /= ApprovedBundle(p)
           THEN /\ hostOps < MaxHostOps
                /\ "hostile_bundle_rejected" \notin cover
                /\ hostOps' = hostOps + 1
                /\ cover'   = cover \cup {"hostile_bundle_rejected"}
                /\ UNCHANGED <<vm, attackerKnows>>
           ELSE LET isCompromised == (b = "BundleA" \/ b = "BundleEvil" \/ vm[v].pcr0 = "RoguePCR0")
                IN /\ (b = "BundleEvil" => hostOps < MaxHostOps)
                   /\ vm' = [vm EXCEPT ![v].bundle      = b,
                                       ![v].appRunning  = TRUE,
                                       ![v].compromised = isCompromised]
                   /\ attackerKnows' = IF isCompromised
                                       THEN attackerKnows \cup vm[v].deks \cup vm[v].decryptedDBs
                                       ELSE attackerKnows
                   /\ hostOps' = IF b = "BundleEvil" THEN hostOps + 1 ELSE hostOps
                   /\ cover' = IF v = "vmB" /\ b = "BundleB" /\ "dbB" \in vm[v].decryptedDBs
                               THEN cover \cup {"vmB_running_legit"}
                               ELSE IF v = "vmA" /\ b = "BundleA"
                               THEN cover \cup {"vmA_compromised_running"}
                               ELSE cover
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB>>

-----------------------------------------------------------------------------
(* Adversarial Host & Compromised Particle A actions *)

\* Host boots an unassigned VM ("vmRogue") with ApprovedPCR0 claiming pcr16="B"
\* and its own un-enrolled keypair "pkRogue" (tests PinEnrolledRecipientKey!).
HostBootsUnassignedApprovedVM ==
  /\ hostOps < MaxHostOps
  /\ ~vm["vmRogue"].booted
  /\ vm' = [vm EXCEPT !["vmRogue"] = [
        booted       |-> TRUE,
        pcr0         |-> "ApprovedPCR0",
        pcr16        |-> "B",
        pcr16Locked  |-> TRUE,
        privKey      |-> "pkRogue",
        bundle       |-> "NONE",
        appRunning   |-> FALSE,
        compromised  |-> FALSE,
        deks         |-> {},
        decryptedDBs |-> {}
     ]]
  /\ hostOps' = hostOps + 1
  /\ cover' = cover \cup {"host_booted_rogue_vm"}
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB,
                 attackerKnows>>

\* Host boots a trojanized unmeasured image (RoguePCR0) in B's enrolled slot
\* (holding "pkB" — enrollment binds the slot's key, NOT the image hash;
\* tests independent IssuerChecksPCR0 and KmsChecksPCR0!).
HostBootsTrojanVMB ==
  /\ hostOps < MaxHostOps
  /\ ~vm["vmB"].booted
  /\ vm' = [vm EXCEPT !["vmB"] = [
        booted       |-> TRUE,
        pcr0         |-> "RoguePCR0",
        pcr16        |-> "B",
        pcr16Locked  |-> TRUE,
        privKey      |-> EnrolledKeyOf("B"),
        bundle       |-> "NONE",
        appRunning   |-> FALSE,
        compromised  |-> TRUE,
        deks         |-> {},
        decryptedDBs |-> {}
     ]]
  /\ hostOps' = hostOps + 1
  /\ cover' = cover \cup {"host_booted_trojan_vmB"}
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB,
                 attackerKnows>>

\* Compromised Particle A mutates unlocked PCR16 to "B" after app code starts.
CompromisedAMutatesPCR16 ==
  /\ vm["vmA"].appRunning
  /\ vm["vmA"].compromised
  /\ ~vm["vmA"].pcr16Locked
  /\ vm["vmA"].pcr16 /= "B"
  /\ vm' = [vm EXCEPT !["vmA"].pcr16 = "B"]
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, attestDocs, pendingKms, envelopes, releasedB,
                 attackerKnows, hostOps, cover>>

\* Host calls KMS Decrypt directly for B's key using the EC2 host IAM role.
HostCallsKmsDirectly ==
  /\ hostOps < MaxHostOps
  /\ IF KmsBlocksHostRole
     THEN /\ "host_direct_kms_denied" \notin cover
          /\ hostOps' = hostOps + 1
          /\ cover' = cover \cup {"host_direct_kms_denied"}
          /\ UNCHANGED attackerKnows
     ELSE /\ hostOps' = hostOps + 1
          /\ attackerKnows' = attackerKnows \cup {ParticleDEK("B")}
          /\ cover' = cover \cup {"host_direct_kms_succeeded"}
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, vm, attestDocs, pendingKms, envelopes, releasedB>>

\* Host dumps confidential memory of VM B (enabled ONLY when NitroMemIsolation = FALSE).
HostDumpsVMBMemory ==
  /\ ~NitroMemIsolation
  /\ vm["vmB"].booted
  /\ (vm["vmB"].deks /= {} \/ vm["vmB"].decryptedDBs /= {})
  /\ attackerKnows' = attackerKnows \cup vm["vmB"].deks \cup vm["vmB"].decryptedDBs
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, vm, attestDocs, pendingKms, envelopes, releasedB,
                 hostOps, cover>>

\* Host uses any stolen DEK to decrypt B's S3 snapshot offline.
HostDecryptsOffline(snap) ==
  /\ snap \in S3Snapshots
  /\ snap.dek \in attackerKnows
  /\ snap.db \notin attackerKnows
  /\ attackerKnows' = attackerKnows \cup {snap.db}
  /\ UNCHANGED <<activeAssign, enrolledKey, assignmentSpent, challenge,
                 issuedNonces, vm, attestDocs, pendingKms, envelopes, releasedB,
                 hostOps, cover>>

Next ==
  \/ \E p \in Particles : IssueChallenge(p)
  \/ RetireAssignmentB
  \/ \E v \in {"vmA", "vmB"}, p \in Particles : BootApprovedVM(v, p)
  \/ \E v \in VMs, n \in issuedNonces : ProduceAttestation(v, n)
  \/ \E p \in Particles, doc \in attestDocs : IssuerSpendAndSubmit(p, doc)
  \/ \E req \in pendingKms : KmsRelease(req)
  \/ \E req \in pendingKms : KmsReject(req)
  \/ \E v \in VMs, env \in envelopes : DeliverEnvelopeToVM(v, env)
  \/ \E v \in VMs, snap \in S3Snapshots : DeliverSnapshotToVM(v, snap)
  \/ \E v \in VMs, b \in Bundles : LaunchAppBundle(v, b)
  \/ HostBootsUnassignedApprovedVM
  \/ HostBootsTrojanVMB
  \/ CompromisedAMutatesPCR16
  \/ HostCallsKmsDirectly
  \/ HostDumpsVMBMemory
  \/ \E snap \in S3Snapshots : HostDecryptsOffline(snap)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Safety invariants — stated directly over concrete protocol state *)

NoCrossAppKeyLeak ==
  /\ (PerParticleKMSKey => ParticleDEK("B") \notin attackerKnows)
  /\ "dbB" \notin attackerKnows

OnlyMeasuredCleanVMHoldsBKey ==
  \A v \in VMs :
    (ParticleDEK("B") \in vm[v].deks /\ PerParticleKMSKey) =>
      /\ vm[v].pcr0 = "ApprovedPCR0"
      /\ vm[v].pcr16 = "B"
      /\ ~vm[v].compromised

NoReleaseToUnauthorizedRecipient ==
  /\ \A r \in releasedB : r.pubKey = enrolledKey["B"]
  /\ \A v \in VMs :
       (ParticleDEK("B") \in vm[v].deks /\ PerParticleKMSKey) =>
         vm[v].privKey = enrolledKey["B"]

AtMostOneRecipientForB ==
  /\ Cardinality({r.pubKey : r \in releasedB}) <= 1
  /\ (PerParticleKMSKey => Cardinality({v \in VMs : ParticleDEK("B") \in vm[v].deks}) <= 1)

NoStaleRelease ==
  \A r \in releasedB : r.authValidAtSpend

CompromisedACannotForgePCR16 ==
  \A doc \in attestDocs : doc.pubKey = EnrolledKeyOf("A") => doc.pcr16 = "A"

-----------------------------------------------------------------------------
(* Nonvacuity cover invariants: MUST be violated in their target configs! *)

CoverLegitBCompletes ==
  ~({"released_B_to_enrolled_vmB", "vmB_decrypted_dbB",
     "vmB_running_legit", "vmA_compromised_running"} \subseteq cover)

CoverHostileAttacksExercised ==
  ~({"host_booted_rogue_vm", "rogue_vm_attested_B_nonce",
     "hostile_snapshot_swap_rejected", "hostile_bundle_rejected",
     "host_direct_kms_denied"} \subseteq cover)

CoverLinearizedPendingKmsAfterRetire ==
  "linearized_release_after_retire" \notin cover

\* Defense-in-depth KMS-only rejection witnesses (violated in ki-defense-kms-*)
CoverKmsOnlyRejectedPCR0 ==
  "kms_only_pcr0_rejected" \notin cover

CoverKmsOnlyRejectedPCR16 ==
  "kms_only_pcr16_rejected" \notin cover

=============================================================================
