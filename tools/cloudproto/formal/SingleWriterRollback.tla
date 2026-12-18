----------------------- MODULE SingleWriterRollback -----------------------
(* Bounded formal model of single-writer fencing across VM handoff and
   crash-restore, plus rollback prevention against hostile S3 replay and
   stale warm-handoff cutover.

   Maps to tools/cloudproto/architecture.html:
   - "Paying for the Particles people use":
     "To move E, start a fresh VM on the first host, verify it and load E's
     encrypted database from S3. Once the replacement is ready, switch
     routing to it and retire the old VM. If startup fails, keep the original
     serving requests."
   - "What about writes?":
     "A Particle that saves changes needs a durable write path before we can
     discard its VM. That includes deciding which VM owns writes during a
     move and recovering acknowledged changes after a crash. Uploading the
     database at shutdown alone would lose data on host failure."
   - Proposal item 7 requirements:
     * Single writer with fencing across handoff and restore
     * Rollback prevention

   Protocol modeled:
   - Durable strongly-consistent control manifest (e.g., DynamoDB conditional
     CAS) stores (epoch, owner, seq, digest) for one Particle.
   - Immutable S3 object store holds authenticated encrypted snapshots
     [seq, digest, parentDigest]. All historical snapshots remain in S3, so a
     hostile EC2 host can attempt to replay any valid older snapshot on
     staging or restore.
   - Writers upload sealed snapshots to S3 BEFORE attempting a conditional CAS
     on the manifest requiring exact (epoch, owner, parentSeq, parentDigest).
   - Writes are acknowledged to clients ONLY after the manifest CAS commits.
   - Planned warm handoff: a replacement VM stages a snapshot, catches up if
     the old writer committed in the meantime, and atomically cuts over by
     incrementing manifest.epoch (fencing the old writer into a zombie state).
     If staging aborts before cutover, the original writer keeps running.
   - Abrupt crash / partition: local uncommitted SQLite RAM is lost; the
     control plane fences the lost owner and restores a fresh VM pinned to
     the durable manifest's (seq, digest). *)

EXTENDS Naturals, FiniteSets

CONSTANTS
  \* Defense switches (all TRUE in safe baseline)
  CheckFenceOnCommit,        \* Manifest CAS checks vm.epoch = manifest.epoch /\ manifest.owner = v
  CheckParentSeqOnCommit,    \* Manifest CAS checks vm.baseSeq = manifest.seq /\ vm.baseDigest = manifest.digest
  CheckBlobDurable,          \* Manifest CAS requires sealed blob to exist in S3 first
  AckBeforeCommit,           \* NEGATIVE CONTROL (FALSE in safe baseline): ack local SQLite write before commit
  VerifySnapshotAtLoad,      \* Restore/staging verifies snapshot (seq, digest) matches manifest head at load
  RequireHeadMatchAtCutover, \* Cutover CAS requires staging VM's (baseSeq, baseDigest) = current manifest head
  \* Bounds
  MaxSeq,                    \* Maximum committed sequence number (3)
  MaxEpoch,                  \* Maximum fencing epoch (3)
  MaxWrites                  \* Maximum distinct client writes (3)

VMs == {"v1", "v2", "v3"}

\* Deterministic allocation order of idle VMs removes renaming symmetry without
\* dropping any concurrency interleaving (v1 starts active; v2 then v3 replace).
NextIdle(vmMap) ==
  IF vmMap["v2"].status = "idle" THEN "v2"
  ELSE IF vmMap["v3"].status = "idle" THEN "v3"
  ELSE "NONE"

IdleVM == [
  status      |-> "idle",
  epoch       |-> 0,
  baseSeq     |-> 0,
  baseDigest  |-> 0,
  dirtySeq    |-> 0,
  dirtyDigest |-> 0,
  staleAtLoad |-> FALSE
]

ActiveV1 == [
  status      |-> "active",
  epoch       |-> 1,
  baseSeq     |-> 0,
  baseDigest  |-> 0,
  dirtySeq    |-> 0,
  dirtyDigest |-> 0,
  staleAtLoad |-> FALSE
]

GenesisBlob == [seq |-> 0, digest |-> 0, parentDigest |-> 0]

VARIABLES
  manifest,      \* [epoch, owner, seq, digest]: strongly consistent durable control manifest
  history,       \* [s \in 0..MaxSeq -> digest]: committed digest at each seq
  s3Blobs,       \* Set of immutable encrypted snapshots in S3
  vm,            \* [v \in VMs -> VM state record]
  nextWriteId,   \* Next unique write digest (1..MaxWrites+1)
  ackedWrites,   \* Ghost: set of [seq, digest] acknowledged to clients
  committedLog,  \* Ghost: set of all manifest commits [epoch, vm, seq, digest, parentDigest, mEpoch, mSeq]
  restoredEpoch, \* Ghost: epoch established by witnessed post-crash restore (0 until reached)
  cover          \* Ghost: nonvacuity milestones reached

vars == <<manifest, history, s3Blobs, vm, nextWriteId, ackedWrites,
          committedLog, restoredEpoch, cover>>

Init ==
  /\ manifest      = [epoch |-> 1, owner |-> "v1", seq |-> 0, digest |-> 0]
  /\ history       = [s \in 0..MaxSeq |-> 0]
  /\ s3Blobs       = {GenesisBlob}
  /\ vm            = [v \in VMs |-> IF v = "v1" THEN ActiveV1 ELSE IdleVM]
  /\ nextWriteId   = 1
  /\ ackedWrites   = {}
  /\ committedLog  = {}
  /\ restoredEpoch = 0
  /\ cover         = {}

-----------------------------------------------------------------------------
(* Writer path: local SQLite write -> S3 upload -> fenced manifest CAS *)

\* Active or zombie VM accepts a client mutation into local SQLite memory.
LocalWrite(v) ==
  /\ vm[v].status \in {"active", "zombie"}
  /\ vm[v].dirtySeq = 0
  /\ vm[v].baseSeq < MaxSeq
  /\ nextWriteId <= MaxWrites
  /\ LET nSeq == vm[v].baseSeq + 1
         nDig == nextWriteId
     IN /\ vm' = [vm EXCEPT ![v].dirtySeq = nSeq, ![v].dirtyDigest = nDig]
        /\ nextWriteId' = nextWriteId + 1
        \* Negative control: acknowledging before durable commit (e.g., upload at shutdown only)
        /\ ackedWrites' = IF AckBeforeCommit
                          THEN ackedWrites \cup {[seq |-> nSeq, digest |-> nDig]}
                          ELSE ackedWrites
  /\ UNCHANGED <<manifest, history, s3Blobs, committedLog, restoredEpoch, cover>>

\* Active or zombie VM uploads sealed encrypted snapshot to S3.
\* Note: S3 is append-only/immutable; a zombie upload is orphaned unless manifest CAS accepts it.
UploadBlob(v) ==
  /\ vm[v].status \in {"active", "zombie"}
  /\ vm[v].dirtySeq > 0
  /\ LET blob == [seq          |-> vm[v].dirtySeq,
                  digest       |-> vm[v].dirtyDigest,
                  parentDigest |-> vm[v].baseDigest]
     IN /\ blob \notin s3Blobs
        /\ s3Blobs' = s3Blobs \cup {blob}
  /\ UNCHANGED <<manifest, history, vm, nextWriteId, ackedWrites, committedLog, restoredEpoch, cover>>

\* Active or zombie VM executes conditional manifest CAS to commit its write.
CommitWrite(v) ==
  /\ vm[v].status \in {"active", "zombie"}
  /\ vm[v].dirtySeq > 0
  /\ LET blob == [seq          |-> vm[v].dirtySeq,
                  digest       |-> vm[v].dirtyDigest,
                  parentDigest |-> vm[v].baseDigest]
     IN /\ (CheckBlobDurable => blob \in s3Blobs)
        /\ (CheckFenceOnCommit => (vm[v].epoch = manifest.epoch /\ manifest.owner = v))
        /\ (CheckParentSeqOnCommit => (vm[v].baseSeq = manifest.seq /\ vm[v].baseDigest = manifest.digest))
        /\ manifest' = [manifest EXCEPT !.seq = vm[v].dirtySeq, !.digest = vm[v].dirtyDigest]
        /\ history'  = [history EXCEPT ![vm[v].dirtySeq] = vm[v].dirtyDigest]
        /\ vm' = [vm EXCEPT ![v].baseSeq     = vm[v].dirtySeq,
                            ![v].baseDigest  = vm[v].dirtyDigest,
                            ![v].dirtySeq    = 0,
                            ![v].dirtyDigest = 0]
        /\ ackedWrites' = ackedWrites \cup {[seq |-> vm[v].dirtySeq, digest |-> vm[v].dirtyDigest]}
        /\ committedLog' = committedLog \cup {
              [epoch        |-> vm[v].epoch,
               vm           |-> v,
               seq          |-> vm[v].dirtySeq,
               digest       |-> vm[v].dirtyDigest,
               parentDigest |-> vm[v].baseDigest,
               mEpoch       |-> manifest.epoch,
               mSeq         |-> manifest.seq]
           }
        /\ cover' = cover
                    \cup (IF "planned_handoff_done" \in cover /\ vm[v].epoch >= 2 /\ manifest.owner = v
                          THEN {"commit_after_handoff"} ELSE {})
                    \cup (IF "crash_restore_done" \in cover /\ restoredEpoch > 0 /\
                             vm[v].epoch = restoredEpoch /\ manifest.owner = v
                          THEN {"commit_in_restored_epoch"} ELSE {})
                    \cup (IF "failed_handoff_aborted" \in cover /\ v = "v1"
                          THEN {"original_commits_after_failed_handoff"} ELSE {})
  /\ UNCHANGED <<s3Blobs, nextWriteId, restoredEpoch>>

\* Zombie writer attempts manifest CAS and is rejected by fencing (nonvacuity!).
ZombieCommitRejected(v) ==
  /\ vm[v].status = "zombie"
  /\ vm[v].dirtySeq > 0
  /\ CheckFenceOnCommit
  /\ (vm[v].epoch /= manifest.epoch \/ manifest.owner /= v)
  /\ "zombie_commit_fenced" \notin cover
  /\ cover' = cover \cup {"zombie_commit_fenced"}
  /\ UNCHANGED <<manifest, history, s3Blobs, vm, nextWriteId, ackedWrites, committedLog, restoredEpoch>>

-----------------------------------------------------------------------------
(* Handoff, Crash, Restore, and Hostile S3 Rollback Attack *)

\* Control plane starts a replacement VM (warm handoff OR crash restore).
\* Hostile host picks ANY historical encrypted snapshot `blob \in s3Blobs` to feed it!
StageReplacement(blob) ==
  /\ NextIdle(vm) /= "NONE"
  /\ ~\E u \in VMs : vm[u].status = "staging"
  /\ blob \in s3Blobs
  /\ LET v == NextIdle(vm)
         isStale == (blob.seq /= manifest.seq \/ blob.digest /= manifest.digest)
     IN IF VerifySnapshotAtLoad /\ isStale
        THEN \* Hostile rollback replay rejected at load time!
             \* All stale/orphaned blobs are blocked from staging; record the
             \* cover witness when a stale rollback replay is rejected during
             \* post-crash recovery before restore completes.
             /\ blob.seq < manifest.seq
             /\ "crash_dirty_after_durable" \in cover
             /\ manifest.owner = "NONE"
             /\ "crash_restore_done" \notin cover
             /\ "crash_rollback_blocked" \notin cover
             /\ cover' = cover \cup {"crash_rollback_blocked"}
             /\ UNCHANGED vm
        ELSE /\ vm' = [vm EXCEPT ![v] = [
                   status      |-> "staging",
                   epoch       |-> 0,
                   baseSeq     |-> blob.seq,
                   baseDigest  |-> blob.digest,
                   dirtySeq    |-> 0,
                   dirtyDigest |-> 0,
                   staleAtLoad |-> isStale
                ]]
             /\ cover' = cover
  /\ UNCHANGED <<manifest, history, s3Blobs, nextWriteId, ackedWrites, committedLog, restoredEpoch>>

\* Staging VM catches up to a newer manifest head committed during warm handoff.
CatchUpStaging(v, blob) ==
  /\ vm[v].status = "staging"
  /\ (vm[v].baseSeq /= manifest.seq \/ vm[v].baseDigest /= manifest.digest)
  /\ blob \in s3Blobs
  /\ blob.seq = manifest.seq /\ blob.digest = manifest.digest
  /\ vm' = [vm EXCEPT ![v].baseSeq     = blob.seq,
                      ![v].baseDigest  = blob.digest,
                      ![v].staleAtLoad = FALSE]
  /\ UNCHANGED <<manifest, history, s3Blobs, nextWriteId, ackedWrites, committedLog, restoredEpoch, cover>>

\* Failed handoff: staging VM fails startup before cutover; original writer keeps running.
AbortStaging(v) ==
  /\ vm[v].status = "staging"
  /\ manifest.owner /= "NONE"   \* Warm handoff failure while original is alive
  /\ vm' = [vm EXCEPT ![v] = IdleVM]
  /\ cover' = cover \cup {"failed_handoff_aborted"}
  /\ UNCHANGED <<manifest, history, s3Blobs, nextWriteId, ackedWrites, committedLog, restoredEpoch>>

\* Atomic fenced cutover: advances manifest.epoch, fences any previous active owner
\* into "zombie" (worst case: it hasn't shut down yet), and activates staging VM v.
CutoverHandoff(v) ==
  /\ vm[v].status = "staging"
  /\ manifest.epoch < MaxEpoch
  /\ (RequireHeadMatchAtCutover =>
        (vm[v].baseSeq = manifest.seq /\ vm[v].baseDigest = manifest.digest))
  /\ LET old == manifest.owner
         newEpoch == manifest.epoch + 1
         crashRestoreWitness ==
           old = "NONE" /\ manifest.seq > 0 /\
           "crash_rollback_blocked" \in cover /\ "crash_restore_done" \notin cover
     IN /\ manifest' = [manifest EXCEPT !.epoch = newEpoch, !.owner = v]
        /\ vm' = [u \in VMs |->
                    IF u = v
                    THEN [vm[v] EXCEPT !.status = "active", !.epoch = newEpoch]
                    ELSE IF u = old /\ vm[old].status = "active"
                    THEN [vm[old] EXCEPT !.status = "zombie"]
                    ELSE vm[u]]
        /\ restoredEpoch' = IF crashRestoreWitness THEN newEpoch ELSE restoredEpoch
        /\ cover' = cover
                    \cup (IF old /= "NONE" THEN {"planned_handoff_done"} ELSE {})
                    \cup (IF crashRestoreWitness THEN {"crash_restore_done"} ELSE {})
  /\ UNCHANGED <<history, s3Blobs, nextWriteId, ackedWrites, committedLog>>

\* Abrupt host/VM crash: active owner dies immediately, losing uncommitted RAM!
CrashActiveVM(v) ==
  /\ manifest.owner = v
  /\ vm[v].status = "active"
  /\ manifest.epoch < MaxEpoch
  /\ manifest' = [manifest EXCEPT !.owner = "NONE"]
  /\ vm' = [vm EXCEPT ![v] = [vm[v] EXCEPT !.status = "crashed",
                                           !.dirtySeq = 0,
                                           !.dirtyDigest = 0]]
  /\ cover' = cover \cup (IF vm[v].dirtySeq > 0 /\ manifest.seq > 0
                          THEN {"crash_dirty_after_durable"}
                          ELSE {})
  /\ UNCHANGED <<history, s3Blobs, nextWriteId, ackedWrites, committedLog, restoredEpoch>>

\* Network partition / unresponsive host: control plane fences owner (epoch+1, owner=NONE),
\* while the old VM remains alive as a zombie still holding its old epoch!
PartitionFenceOwner(v) ==
  /\ manifest.owner = v
  /\ vm[v].status = "active"
  /\ manifest.epoch < MaxEpoch
  /\ manifest' = [manifest EXCEPT !.epoch = manifest.epoch + 1, !.owner = "NONE"]
  /\ vm' = [vm EXCEPT ![v].status = "zombie"]
  /\ UNCHANGED <<history, s3Blobs, nextWriteId, ackedWrites, committedLog, restoredEpoch, cover>>

Next ==
  \/ \E v \in VMs : LocalWrite(v)
  \/ \E v \in VMs : UploadBlob(v)
  \/ \E v \in VMs : CommitWrite(v)
  \/ \E v \in VMs : ZombieCommitRejected(v)
  \/ \E b \in s3Blobs : StageReplacement(b)
  \/ \E v \in VMs, b \in s3Blobs : CatchUpStaging(v, b)
  \/ \E v \in VMs : AbortStaging(v)
  \/ \E v \in VMs : CutoverHandoff(v)
  \/ \E v \in VMs : CrashActiveVM(v)
  \/ \E v \in VMs : PartitionFenceOwner(v)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Safety invariants *)

\* At most one VM is active, and any active VM holds the exact current manifest epoch & owner.
SingleActiveOwnerEpoch ==
  /\ Cardinality({v \in VMs : vm[v].status = "active"}) <= 1
  /\ \A v \in VMs : vm[v].status = "active" =>
       (manifest.owner = v /\ vm[v].epoch = manifest.epoch)

\* No fenced/superseded zombie writer ever commits to the durable manifest.
NoFencedZombieCommit ==
  \A c \in committedLog : c.epoch = c.mEpoch

\* Committed history never forks: at most one digest per sequence number,
\* chained linearly to the committed parent digest.
NoForkOrSplitBrain ==
  /\ \A c1, c2 \in committedLog : c1.seq = c2.seq => c1.digest = c2.digest
  /\ \A c \in committedLog :
       IF c.seq = 1
       THEN c.parentDigest = 0
       ELSE \E p \in committedLog : p.seq = c.seq - 1 /\ p.digest = c.parentDigest

\* Every client-acknowledged write is permanently preserved in durable history
\* and survives crashes, partitions, handoffs, and restores.
AckedWritesDurable ==
  \A a \in ackedWrites : a.seq <= manifest.seq /\ history[a.seq] = a.digest

\* No acknowledged write is ever permanently lost (e.g., dropped from RAM on crash
\* before durable commit).
NoAckedWriteLostOnCrash ==
  \A a \in ackedWrites :
    \/ (a.seq <= manifest.seq /\ history[a.seq] = a.digest)
    \/ (\E v \in VMs : vm[v].status = "active" /\ vm[v].dirtySeq = a.seq /\ vm[v].dirtyDigest = a.digest)

\* Manifest sequence never rolls back below any prior commit.
NoRollbackManifest ==
  \A c \in committedLog : manifest.seq >= c.seq

\* No active writer ever operates on a rolled-back / stale state below manifest head.
NoRollbackOnActivation ==
  \A v \in VMs : vm[v].status = "active" =>
    (vm[v].baseSeq = manifest.seq /\ vm[v].baseDigest = manifest.digest)

\* No staging VM accepts a hostile stale S3 snapshot replay at load time.
NoStaleSnapshotLoaded ==
  \A v \in VMs : ~vm[v].staleAtLoad

\* Durable manifest always references a blob durably stored in S3.
ManifestPointsToDurableBlob ==
  \E b \in s3Blobs : b.seq = manifest.seq /\ b.digest = manifest.digest

-----------------------------------------------------------------------------
(* Nonvacuity cover invariants: MUST be violated in baseline config! *)

\* Proves: planned handoff succeeds, old zombie attempts commit and is fenced,
\* and the new writer commits after handoff at a higher epoch!
CoverHandoffAndZombieFenced ==
  ~({"planned_handoff_done", "zombie_commit_fenced",
     "commit_after_handoff"} \subseteq cover)

\* Proves strict temporal sequence: prior durable commit -> dirty crash losing
\* uncommitted RAM -> hostile S3 rollback replay rejected during recovery ->
\* restore activates replacement -> subsequent commit in the restored epoch!
CoverCrashRestoreAndRollbackBlocked ==
  ~({"crash_dirty_after_durable", "crash_rollback_blocked",
     "crash_restore_done", "commit_in_restored_epoch"} \subseteq cover)

\* Proves: failed handoff leaves original writer healthy and able to commit!
CoverFailedHandoffKeepsOriginal ==
  ~({"failed_handoff_aborted", "original_commits_after_failed_handoff"} \subseteq cover)

=============================================================================
