package conformance_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/writestore"
)

// TestConformance_SingleWriterRollback_HandoffCrashRestoreAndObjectLock maps
// SingleWriterRollback.tla onto the real writestore.ImmutableStore,
// writestore.ManifestService, and writestore.EncryptedSQLiteVM with live SQLite
// tables and AES-256-GCM encryption.
func TestConformance_SingleWriterRollback_HandoffCrashRestoreAndObjectLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC))

	deleteRole, err := writestore.NewDeleteRole()
	if err != nil {
		t.Fatalf("NewDeleteRole: %v", err)
	}
	recoveryRole, err := writestore.NewRecoveryRole()
	if err != nil {
		t.Fatalf("NewRecoveryRole: %v", err)
	}
	rogueRecoveryRole, err := writestore.NewRecoveryRole()
	if err != nil {
		t.Fatalf("NewRecoveryRole(rogue): %v", err)
	}

	const (
		particleID = "particle-writer-a"
		retention  = 24 * time.Hour
	)

	store := writestore.NewImmutableStore(
		writestore.WithStoreClock(clk.Now),
		writestore.WithDeleteRole(deleteRole),
		writestore.WithDefaultRetention(retention),
	)
	manifest, err := writestore.OpenManifestService(
		filepath.Join(t.TempDir(), "manifest.sqlite"),
		store,
		writestore.WithManifestClock(clk.Now),
		writestore.WithRecoveryRole(recoveryRole),
	)
	if err != nil {
		t.Fatalf("OpenManifestService: %v", err)
	}
	t.Cleanup(func() { _ = manifest.Close() })

	keys := writestore.NewKeyStore()
	genesisBlob, genesisDEK, err := writestore.BootstrapGenesisSQLite(ctx, particleID, keys, func(db *sql.DB) error {
		_, err := db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT NOT NULL);`)
		if err != nil {
			return err
		}
		_, err = db.Exec(`INSERT INTO notes (body) VALUES ('genesis-v0');`)
		return err
	}, retention)
	if err != nil {
		t.Fatalf("BootstrapGenesisSQLite: %v", err)
	}
	genesisBlob, err = store.PutObject(genesisBlob)
	if err != nil {
		t.Fatalf("PutObject(genesis): %v", err)
	}

	man, err := manifest.InitParticle(ctx, particleID, "vm-1", genesisBlob)
	if err != nil {
		t.Fatalf("InitParticle: %v", err)
	}
	if man.Epoch != 1 || man.Seq != 0 || man.OwnerVM != "vm-1" {
		t.Fatalf("unexpected genesis manifest: %+v", man)
	}

	openVM := func(t *testing.T, vmID string, epoch int64, blob writestore.BlobRecord) *writestore.EncryptedSQLiteVM {
		t.Helper()
		dek, err := keys.Get(blob.KeyID)
		if err != nil {
			t.Fatalf("keys.Get(%s): %v", blob.KeyID, err)
		}
		vm, err := writestore.OpenEncryptedSQLiteVM(ctx, writestore.VMConfig{
			ParticleID: particleID,
			VMID:       vmID,
			Epoch:      epoch,
			Store:      store,
			Manifest:   manifest,
			Keys:       keys,
			Retention:  retention,
		}, blob, dek)
		if err != nil {
			t.Fatalf("OpenEncryptedSQLiteVM(%s): %v", vmID, err)
		}
		t.Cleanup(func() { _ = vm.Close() })
		return vm
	}

	readNotes := func(t *testing.T, vm *writestore.EncryptedSQLiteVM) []string {
		t.Helper()
		rows, err := vm.QueryStringSlice(ctx, `SELECT body FROM notes ORDER BY id ASC`)
		if err != nil {
			t.Fatalf("QueryStringSlice: %v", err)
		}
		return rows
	}

	// Open vm-1 on genesis and commit seq=1.
	vm1 := openVM(t, "vm-1", 1, genesisBlob)
	if _, err := vm1.Exec(ctx, `INSERT INTO notes (body) VALUES ('commit-seq-1');`); err != nil {
		t.Fatalf("vm1.Exec(seq1): %v", err)
	}
	r1, err := vm1.Save(ctx, "op-seq-1")
	if err != nil {
		t.Fatalf("vm1.Save(seq1): %v", err)
	}
	if r1.Seq != 1 || r1.Epoch != 1 {
		t.Fatalf("unexpected r1: %+v", r1)
	}
	blobSeq1, err := store.GetObject(particleID, r1.VersionID)
	if err != nil {
		t.Fatalf("GetObject(seq1): %v", err)
	}
	_ = genesisDEK

	// 1. Failed handoff (AbortStaging) leaves original active writer healthy and able to commit.
	if _, err := manifest.StageReplacement(ctx, writestore.StageRequest{
		ParticleID:  particleID,
		VMID:        "vm-aborted",
		OfferedBlob: blobSeq1,
	}); err != nil {
		t.Fatalf("StageReplacement(vm-aborted): %v", err)
	}
	if err := manifest.AbortStaging(ctx, particleID, "vm-aborted"); err != nil {
		t.Fatalf("AbortStaging: %v", err)
	}
	if _, hasStaging, err := manifest.ReadStaging(ctx, particleID); err != nil || hasStaging {
		t.Fatalf("expected staging cleared after AbortStaging: has=%v err=%v", hasStaging, err)
	}
	if _, err := vm1.Exec(ctx, `INSERT INTO notes (body) VALUES ('commit-seq-2-after-abort');`); err != nil {
		t.Fatalf("vm1.Exec(seq2): %v", err)
	}
	r2, err := vm1.Save(ctx, "op-seq-2")
	if err != nil {
		t.Fatalf("vm1.Save(seq2 after abort): %v", err)
	}
	if r2.Seq != 2 || r2.Epoch != 1 {
		t.Fatalf("unexpected r2: %+v", r2)
	}
	blobSeq2, err := store.GetObject(particleID, r2.VersionID)
	if err != nil {
		t.Fatalf("GetObject(seq2): %v", err)
	}

	// 2. Concurrent commit during staging triggers ErrStaleCutover (NoRollbackOnActivation),
	//    then CatchUpStaging + ReloadFromBlob + CutoverHandoff succeeds, advancing epoch
	//    and fencing old zombie vm-1 (NoFencedZombieCommit, SingleActiveOwnerEpoch).
	if _, err := manifest.StageReplacement(ctx, writestore.StageRequest{
		ParticleID:  particleID,
		VMID:        "vm-2",
		OfferedBlob: blobSeq2,
	}); err != nil {
		t.Fatalf("StageReplacement(vm-2 at seq2): %v", err)
	}
	vm2 := openVM(t, "vm-2", 0, blobSeq2)

	// Active vm-1 commits seq=3 while vm-2 is staged on seq=2.
	if _, err := vm1.Exec(ctx, `INSERT INTO notes (body) VALUES ('commit-seq-3-concurrent');`); err != nil {
		t.Fatalf("vm1.Exec(seq3): %v", err)
	}
	r3, err := vm1.Save(ctx, "op-seq-3")
	if err != nil {
		t.Fatalf("vm1.Save(seq3): %v", err)
	}
	blobSeq3, err := store.GetObject(particleID, r3.VersionID)
	if err != nil {
		t.Fatalf("GetObject(seq3): %v", err)
	}

	// Cutover with stale staged vm-2 MUST fail with ErrStaleCutover.
	if _, err := manifest.CutoverHandoff(ctx, particleID, "vm-2"); !errors.Is(err, writestore.ErrStaleCutover) {
		t.Fatalf("CutoverHandoff while stale: got %v, want ErrStaleCutover", err)
	}

	// CatchUpStaging with an older blob (seq1) MUST fail with ErrRollbackDetected.
	if _, err := manifest.CatchUpStaging(ctx, particleID, "vm-2", blobSeq1); !errors.Is(err, writestore.ErrRollbackDetected) {
		t.Fatalf("CatchUpStaging with stale blob: got %v, want ErrRollbackDetected", err)
	}

	// CatchUpStaging + ReloadFromBlob with current head (seq3), then CutoverHandoff succeeds.
	if _, err := manifest.CatchUpStaging(ctx, particleID, "vm-2", blobSeq3); err != nil {
		t.Fatalf("CatchUpStaging(seq3): %v", err)
	}
	dekSeq3, err := keys.Get(blobSeq3.KeyID)
	if err != nil {
		t.Fatalf("keys.Get(seq3): %v", err)
	}
	if err := vm2.ReloadFromBlob(ctx, blobSeq3, dekSeq3); err != nil {
		t.Fatalf("vm2.ReloadFromBlob(seq3): %v", err)
	}
	manAfterHandoff, err := manifest.CutoverHandoff(ctx, particleID, "vm-2")
	if err != nil {
		t.Fatalf("CutoverHandoff(vm-2): %v", err)
	}
	if manAfterHandoff.Epoch != 2 || manAfterHandoff.OwnerVM != "vm-2" || manAfterHandoff.Seq != 3 {
		t.Fatalf("unexpected manifest after handoff: %+v", manAfterHandoff)
	}
	if err := vm2.Activate(manAfterHandoff.Epoch); err != nil {
		t.Fatalf("vm2.Activate: %v", err)
	}

	// Zombie vm-1 (still holding epoch=1) MUST be fenced with ErrFenced (NoFencedZombieCommit).
	if _, err := vm1.Exec(ctx, `INSERT INTO notes (body) VALUES ('zombie-write');`); err != nil {
		t.Fatalf("vm1.Exec(zombie): %v", err)
	}
	if _, err := vm1.Save(ctx, "op-zombie"); !errors.Is(err, writestore.ErrFenced) {
		t.Fatalf("fenced zombie vm-1 Save: got %v, want ErrFenced", err)
	}

	// New owner vm-2 commits cleanly in epoch=2 -> seq=4, preserving all earlier commits.
	if _, err := vm2.Exec(ctx, `INSERT INTO notes (body) VALUES ('commit-seq-4-by-vm2');`); err != nil {
		t.Fatalf("vm2.Exec(seq4): %v", err)
	}
	r4, err := vm2.Save(ctx, "op-seq-4")
	if err != nil {
		t.Fatalf("vm2.Save(seq4): %v", err)
	}
	if r4.Seq != 4 || r4.Epoch != 2 {
		t.Fatalf("unexpected r4: %+v", r4)
	}
	blobSeq4, err := store.GetObject(particleID, r4.VersionID)
	if err != nil {
		t.Fatalf("GetObject(seq4): %v", err)
	}

	// 3. Abrupt crash after durable commit + dirty uncommitted edit loses ONLY the
	//    uncommitted edit, preserves all acked commits (AckedWritesDurable,
	//    NoAckedWriteLostOnCrash), rejects hostile host S3 replay of older revision
	//    (NoStaleSnapshotLoaded, ErrRollbackDetected), and commits cleanly in recovered epoch.
	if _, err := vm2.Exec(ctx, `INSERT INTO notes (body) VALUES ('uncommitted-dirty-edit-lost-on-crash');`); err != nil {
		t.Fatalf("vm2.Exec(dirty): %v", err)
	}
	if err := vm2.Crash(); err != nil {
		t.Fatalf("vm2.Crash: %v", err)
	}
	fencedMan, err := manifest.FenceOwner(ctx, particleID, "vm-2 abrupt crash")
	if err != nil {
		t.Fatalf("FenceOwner: %v", err)
	}
	if fencedMan.Epoch != 3 || fencedMan.OwnerVM != "" || fencedMan.Seq != 4 {
		t.Fatalf("unexpected manifest after crash fence: %+v", fencedMan)
	}

	// Hostile EC2 host replays older retained S3 snapshots (genesis, seq1, seq2, seq3) to vm-3 -> MUST fail!
	for _, staleBlob := range []writestore.BlobRecord{genesisBlob, blobSeq1, blobSeq2, blobSeq3} {
		if _, err := manifest.StageReplacement(ctx, writestore.StageRequest{
			ParticleID:  particleID,
			VMID:        "vm-3",
			OfferedBlob: staleBlob,
		}); !errors.Is(err, writestore.ErrRollbackDetected) {
			t.Fatalf("hostile S3 replay of seq=%d: got %v, want ErrRollbackDetected", staleBlob.Seq, err)
		}
	}

	// Recovery VM vm-3 loads genuine head blobSeq4, activates epoch=4, verifies all
	// acked commits survived and dirty edit is absent, then commits seq=5.
	if _, err := manifest.StageReplacement(ctx, writestore.StageRequest{
		ParticleID:  particleID,
		VMID:        "vm-3",
		OfferedBlob: blobSeq4,
	}); err != nil {
		t.Fatalf("StageReplacement(vm-3 at seq4): %v", err)
	}
	recMan, err := manifest.CutoverHandoff(ctx, particleID, "vm-3")
	if err != nil {
		t.Fatalf("CutoverHandoff(vm-3): %v", err)
	}
	if recMan.Epoch != 4 || recMan.OwnerVM != "vm-3" {
		t.Fatalf("unexpected recovered manifest: %+v", recMan)
	}
	vm3 := openVM(t, "vm-3", recMan.Epoch, blobSeq4)
	wantAfterCrash := []string{
		"genesis-v0",
		"commit-seq-1",
		"commit-seq-2-after-abort",
		"commit-seq-3-concurrent",
		"commit-seq-4-by-vm2",
	}
	if got := readNotes(t, vm3); !slices.Equal(got, wantAfterCrash) {
		t.Fatalf("recovered SQLite rows mismatch:\ngot:  %v\nwant: %v", got, wantAfterCrash)
	}
	if _, err := vm3.Exec(ctx, `INSERT INTO notes (body) VALUES ('commit-seq-5-post-recovery');`); err != nil {
		t.Fatalf("vm3.Exec(seq5): %v", err)
	}
	r5, err := vm3.Save(ctx, "op-seq-5")
	if err != nil {
		t.Fatalf("vm3.Save(seq5): %v", err)
	}
	if r5.Seq != 5 || r5.Epoch != 4 {
		t.Fatalf("unexpected r5: %+v", r5)
	}

	// 4. Separate-authority OperatorRestore recovers historical seq=1 under seq+1 (=6)
	//    with a fresh DEK and SourceRevision=1 recorded while rejecting unauthorized callers.
	reseal := writestore.MakeResealFunc(keys, retention)

	// 4a. Missing/zero authority rejected.
	if _, err := manifest.OperatorRestore(ctx, writestore.RestoreRequest{
		ParticleID: particleID,
		TargetSeq:  1,
		NewOwnerVM: "vm-restore",
		ResealFn:   reseal,
		OpID:       "op-restore-unauth-1",
	}); !errors.Is(err, writestore.ErrRecoveryUnauthorized) {
		t.Fatalf("OperatorRestore without authority: got %v, want ErrRecoveryUnauthorized", err)
	}

	// 4b. Rogue role authority rejected.
	rogueAuth := rogueRecoveryRole.IssueRecoveryAuthority("rogue-op", particleID, 1, "vm-restore", "op-restore-unauth-2", "unauthorized restore", clk.Now().Add(time.Hour))
	if _, err := manifest.OperatorRestore(ctx, writestore.RestoreRequest{
		ParticleID:   particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-restore",
		RecoveryAuth: rogueAuth,
		ResealFn:     reseal,
		OpID:         "op-restore-unauth-2",
	}); !errors.Is(err, writestore.ErrRecoveryUnauthorized) {
		t.Fatalf("OperatorRestore with rogue RecoveryRole: got %v, want ErrRecoveryUnauthorized", err)
	}

	// 4c. Valid separate-authority restore to TargetSeq=1 succeeds at seq=6, epoch=5, fresh DEK.
	validRecoveryAuth := recoveryRole.IssueRecoveryAuthority("oncall-sre", particleID, 1, "vm-restore", "op-restore-seq1", "restore before bad migration", clk.Now().Add(time.Hour))
	restoreReceipt, err := manifest.OperatorRestore(ctx, writestore.RestoreRequest{
		ParticleID:   particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-restore",
		RecoveryAuth: validRecoveryAuth,
		ResealFn:     reseal,
		OpID:         "op-restore-seq1",
	})
	if err != nil {
		t.Fatalf("OperatorRestore(seq1): %v", err)
	}
	if restoreReceipt.Seq != 6 || restoreReceipt.Epoch != 5 || !restoreReceipt.HasSourceRevision || restoreReceipt.SourceRevision != 1 {
		t.Fatalf("unexpected restore receipt: %+v", restoreReceipt)
	}
	if restoreReceipt.KeyID == blobSeq1.KeyID || restoreReceipt.KeyID == r5.KeyID {
		t.Fatalf("restore must use a fresh DEK: got %q (hist=%q prev=%q)", restoreReceipt.KeyID, blobSeq1.KeyID, r5.KeyID)
	}
	// Previous writer vm-3 is now fenced by restore's epoch bump.
	if _, err := vm3.Exec(ctx, `INSERT INTO notes (body) VALUES ('post-restore-zombie');`); err != nil {
		t.Fatalf("vm3.Exec(post-restore): %v", err)
	}
	if _, err := vm3.Save(ctx, "op-zombie-post-restore"); !errors.Is(err, writestore.ErrFenced) {
		t.Fatalf("vm-3 after OperatorRestore: got %v, want ErrFenced", err)
	}

	// Open restored snapshot and verify exact historical seq=1 rows.
	restoredBlob, err := store.GetObject(particleID, restoreReceipt.VersionID)
	if err != nil {
		t.Fatalf("GetObject(restored): %v", err)
	}
	vmRestored := openVM(t, "vm-restore", restoreReceipt.Epoch, restoredBlob)
	if got := readNotes(t, vmRestored); !slices.Equal(got, []string{"genesis-v0", "commit-seq-1"}) {
		t.Fatalf("restored SQLite rows mismatch: got %v", got)
	}
	commits, err := manifest.ListCommits(ctx, particleID)
	if err != nil {
		t.Fatalf("ListCommits: %v", err)
	}
	if len(commits) != 7 { // seq 0..6
		t.Fatalf("expected 7 commits (seq 0..6), got %d", len(commits))
	}
	last := commits[len(commits)-1]
	if last.Seq != 6 || !last.HasSourceRevision || last.SourceRevision != 1 {
		t.Fatalf("expected audit commit seq=6 with SourceRevision=1, got %+v", last)
	}

	// 5. Object Lock blocks premature deletion and unauthorized deletion.
	if err := store.DeleteObject(particleID, blobSeq1.VersionID, writestore.DeleteAuthority{}); !errors.Is(err, writestore.ErrDeleteUnauthorized) {
		t.Fatalf("delete without DeleteAuthority: got %v, want ErrDeleteUnauthorized", err)
	}
	delAuthEarly := deleteRole.IssueDeleteAuthority("storage-admin", particleID, blobSeq1.VersionID, "early purge", clk.Now().Add(time.Hour))
	if err := store.DeleteObject(particleID, blobSeq1.VersionID, delAuthEarly); !errors.Is(err, writestore.ErrRetentionActive) {
		t.Fatalf("delete while Object Lock retention active: got %v, want ErrRetentionActive", err)
	}
	// Legal hold also blocks deletion even after retention expires.
	holdAuth := deleteRole.IssueDeleteAuthority("legal-admin", particleID, blobSeq1.VersionID, "litigation hold", clk.Now().Add(time.Hour))
	if err := store.SetLegalHold(particleID, blobSeq1.VersionID, true, holdAuth); err != nil {
		t.Fatalf("SetLegalHold(true): %v", err)
	}
	clk.Advance(retention + time.Hour)
	delAuthHeld := deleteRole.IssueDeleteAuthority("storage-admin", particleID, blobSeq1.VersionID, "purge after retention", clk.Now().Add(time.Hour))
	if err := store.DeleteObject(particleID, blobSeq1.VersionID, delAuthHeld); !errors.Is(err, writestore.ErrRetentionActive) {
		t.Fatalf("delete while LegalHold active: got %v, want ErrRetentionActive", err)
	}
	// Release legal hold -> deletion now succeeds with valid DeleteAuthority.
	unholdAuth := deleteRole.IssueDeleteAuthority("legal-admin", particleID, blobSeq1.VersionID, "release hold", clk.Now().Add(time.Hour))
	if err := store.SetLegalHold(particleID, blobSeq1.VersionID, false, unholdAuth); err != nil {
		t.Fatalf("SetLegalHold(false): %v", err)
	}
	if err := store.DeleteObject(particleID, blobSeq1.VersionID, delAuthHeld); err != nil {
		t.Fatalf("delete after retention expiry and legal hold release: %v", err)
	}
}
