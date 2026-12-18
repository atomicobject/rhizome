package writestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testHarness struct {
	t            *testing.T
	particleID   string
	dbPath       string
	now          atomic.Int64
	deleteRole   *DeleteRole
	recoveryRole *RecoveryRole
	store        *ImmutableStore
	manifest     *ManifestService
	keys         *KeyStore
	genesisBlob  BlobRecord
	genesisDEK   [32]byte
}

func newTestHarness(t *testing.T, particleID string, retention time.Duration) *testHarness {
	t.Helper()
	h := &testHarness{
		t:          t,
		particleID: particleID,
		dbPath:     filepath.Join(t.TempDir(), "manifest.sqlite"),
		keys:       NewKeyStore(),
	}
	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	h.now.Store(baseTime.UnixNano())
	clock := func() time.Time { return time.Unix(0, h.now.Load()).UTC() }

	delRole, err := NewDeleteRole()
	if err != nil {
		t.Fatalf("new delete role: %v", err)
	}
	recRole, err := NewRecoveryRole()
	if err != nil {
		t.Fatalf("new recovery role: %v", err)
	}
	h.deleteRole = delRole
	h.recoveryRole = recRole

	h.store = NewImmutableStore(
		WithStoreClock(clock),
		WithDeleteRole(delRole),
		WithDefaultRetention(retention),
	)
	man, err := OpenManifestService(
		h.dbPath,
		h.store,
		WithManifestClock(clock),
		WithRecoveryRole(recRole),
	)
	if err != nil {
		t.Fatalf("open manifest service: %v", err)
	}
	h.manifest = man
	t.Cleanup(func() { _ = h.manifest.Close() })

	genesis, dek, err := BootstrapGenesisSQLite(t.Context(), particleID, h.keys, func(db *sql.DB) error {
		_, err := db.Exec(`
			CREATE TABLE reports (
				id TEXT PRIMARY KEY,
				title TEXT NOT NULL
			);
			INSERT INTO reports (id, title) VALUES ('r0', 'genesis-report');
		`)
		return err
	}, 0)
	if err != nil {
		t.Fatalf("bootstrap genesis sqlite: %v", err)
	}
	storedGenesis, err := h.store.PutObject(genesis)
	if err != nil {
		t.Fatalf("put genesis blob: %v", err)
	}
	if _, err := h.manifest.InitParticle(t.Context(), particleID, "vm-1", storedGenesis); err != nil {
		t.Fatalf("init particle: %v", err)
	}
	h.genesisBlob = storedGenesis
	h.genesisDEK = dek
	return h
}

func (h *testHarness) advanceClock(d time.Duration) {
	h.now.Add(int64(d))
}

func (h *testHarness) currentTime() time.Time {
	return time.Unix(0, h.now.Load()).UTC()
}

func (h *testHarness) openVM(vmID string, epoch int64, blob BlobRecord, commitFn func(context.Context, CommitRequest) (CommitReceipt, error)) *EncryptedSQLiteVM {
	h.t.Helper()
	dek, err := h.keys.Get(blob.KeyID)
	if err != nil {
		h.t.Fatalf("get key %q: %v", blob.KeyID, err)
	}
	vm, err := OpenEncryptedSQLiteVM(h.t.Context(), VMConfig{
		ParticleID: h.particleID,
		VMID:       vmID,
		Epoch:      epoch,
		Store:      h.store,
		Manifest:   h.manifest,
		Keys:       h.keys,
		CommitFn:   commitFn,
	}, blob, dek)
	if err != nil {
		h.t.Fatalf("open vm %q: %v", vmID, err)
	}
	h.t.Cleanup(func() { _ = vm.Close() })
	return vm
}

func (h *testHarness) reportTitles(vm *EncryptedSQLiteVM) []string {
	h.t.Helper()
	if err := vm.VerifyIntegrity(h.t.Context()); err != nil {
		h.t.Fatalf("verify sqlite integrity: %v", err)
	}
	titles, err := vm.QueryStringSlice(h.t.Context(), `SELECT title FROM reports ORDER BY id ASC`)
	if err != nil {
		h.t.Fatalf("query reports: %v", err)
	}
	return titles
}

// TestPlannedWarmHandoffFencesZombieVM verifies:
// - Active VM1 commits seq=1.
// - Replacement VM2 stages seq=1 and cuts over (Epoch advances 1 -> 2).
// - Old zombie VM1 tries to save seq=2 using Epoch=1 -> rejected with ErrFenced.
// - Active VM2 commits seq=2 at Epoch=2 -> succeeds and persists durably.
func TestPlannedWarmHandoffFencesZombieVM(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-handoff", 24*time.Hour)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'q1-summary')`); err != nil {
		t.Fatalf("vm1 exec: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-vm1-seq1")
	if err != nil {
		t.Fatalf("vm1 save seq=1: %v", err)
	}
	if r1.Seq != 1 || r1.Epoch != 1 || r1.AlreadyCommitted {
		t.Fatalf("unexpected receipt r1: %+v", r1)
	}

	// Stage replacement VM2 on verified manifest head (seq=1).
	headBlob, err := h.store.GetObject(h.particleID, r1.VersionID)
	if err != nil {
		t.Fatalf("get head blob: %v", err)
	}
	staged, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-2",
		OfferedBlob: headBlob,
	})
	if err != nil {
		t.Fatalf("stage vm-2: %v", err)
	}
	if staged.BaseSeq != 1 || staged.BaseDigest != r1.Digest {
		t.Fatalf("unexpected staged state: %+v", staged)
	}
	vm2 := h.openVM("vm-2", 0, headBlob, nil)
	if got := h.reportTitles(vm2); !reflect.DeepEqual(got, []string{"genesis-report", "q1-summary"}) {
		t.Fatalf("vm2 initial rows = %v, want [genesis-report q1-summary]", got)
	}

	// Cutover atomically advances epoch (1 -> 2) and fences vm-1.
	manAfter, err := h.manifest.CutoverHandoff(ctx, h.particleID, "vm-2")
	if err != nil {
		t.Fatalf("cutover to vm-2: %v", err)
	}
	if manAfter.Epoch != 2 || manAfter.OwnerVM != "vm-2" || manAfter.Seq != 1 {
		t.Fatalf("unexpected manifest after cutover: %+v", manAfter)
	}
	if err := vm2.Activate(manAfter.Epoch); err != nil {
		t.Fatalf("activate vm-2: %v", err)
	}

	// Old zombie VM1 still holds Epoch=1 and attempts to commit a conflicting write.
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'zombie-write')`); err != nil {
		t.Fatalf("zombie exec: %v", err)
	}
	if _, err := vm1.Save(ctx, "op-zombie-seq2"); !errors.Is(err, ErrFenced) {
		t.Fatalf("expected ErrFenced for zombie commit, got: %v", err)
	}

	// New owner VM2 commits seq=2 cleanly in Epoch=2.
	if _, err := vm2.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'vm2-legit-write')`); err != nil {
		t.Fatalf("vm2 exec: %v", err)
	}
	r2, err := vm2.Save(ctx, "op-vm2-seq2")
	if err != nil {
		t.Fatalf("vm2 save seq=2: %v", err)
	}
	if r2.Seq != 2 || r2.Epoch != 2 || r2.ParentDigest != r1.Digest {
		t.Fatalf("unexpected receipt r2: %+v", r2)
	}

	// Verify fresh reader loading head sees vm2's write and never sees zombie's write.
	finalBlob, err := h.store.GetObject(h.particleID, r2.VersionID)
	if err != nil {
		t.Fatalf("get final blob: %v", err)
	}
	reader := h.openVM("vm-reader", 0, finalBlob, nil)
	if got := h.reportTitles(reader); !reflect.DeepEqual(got, []string{"genesis-report", "q1-summary", "vm2-legit-write"}) {
		t.Fatalf("final rows = %v, want [genesis-report q1-summary vm2-legit-write]", got)
	}
}

// TestStaleCutoverRejectedThenCatchUpSucceeds mirrors the TLA+ counterexample
// caught by RequireHeadMatchAtCutover:
// - VM2 stages at seq=0.
// - Active VM1 commits seq=1 while staging is in flight.
// - CutoverHandoff rejects with ErrStaleCutover (preserving seq=1!).
// - Hostile stale blob passed to CatchUpStaging is rejected with ErrRollbackDetected.
// - VM2 reloads seq=1, calls CatchUpStaging, and CutoverHandoff succeeds!
func TestStaleCutoverRejectedThenCatchUpSucceeds(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-stale-cutover", 24*time.Hour)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)

	// VM2 begins warm handoff staging at seq=0.
	if _, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-2",
		OfferedBlob: h.genesisBlob,
	}); err != nil {
		t.Fatalf("stage vm-2 at seq=0: %v", err)
	}
	vm2 := h.openVM("vm-2", 0, h.genesisBlob, nil)

	// While VM2 is starting, active VM1 commits seq=1!
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'concurrent-save')`); err != nil {
		t.Fatalf("vm1 exec: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-concurrent-seq1")
	if err != nil {
		t.Fatalf("vm1 save seq=1: %v", err)
	}

	// Attempt to cut over stale VM2 MUST fail with ErrStaleCutover.
	if _, err := h.manifest.CutoverHandoff(ctx, h.particleID, "vm-2"); !errors.Is(err, ErrStaleCutover) {
		t.Fatalf("expected ErrStaleCutover, got: %v", err)
	}

	// Verify staging slot remained active and manifest still belongs to vm-1 at epoch=1.
	man, err := h.manifest.ReadManifest(ctx, h.particleID)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if man.Epoch != 1 || man.OwnerVM != "vm-1" || man.Seq != 1 {
		t.Fatalf("manifest unexpectedly modified after stale cutover: %+v", man)
	}

	// Hostile stale replay during CatchUpStaging must be rejected with ErrRollbackDetected.
	if _, err := h.manifest.CatchUpStaging(ctx, h.particleID, "vm-2", h.genesisBlob); !errors.Is(err, ErrRollbackDetected) {
		t.Fatalf("expected ErrRollbackDetected for stale catch-up blob, got: %v", err)
	}

	// VM2 loads latest head (seq=1), catches up staging, and cuts over cleanly.
	blobSeq1, err := h.store.GetObject(h.particleID, r1.VersionID)
	if err != nil {
		t.Fatalf("get seq=1 blob: %v", err)
	}
	dek1, err := h.keys.Get(blobSeq1.KeyID)
	if err != nil {
		t.Fatalf("get seq=1 dek: %v", err)
	}
	if err := vm2.ReloadFromBlob(ctx, blobSeq1, dek1); err != nil {
		t.Fatalf("vm2 reload seq=1: %v", err)
	}
	if _, err := h.manifest.CatchUpStaging(ctx, h.particleID, "vm-2", blobSeq1); err != nil {
		t.Fatalf("catch up vm-2: %v", err)
	}
	manCutover, err := h.manifest.CutoverHandoff(ctx, h.particleID, "vm-2")
	if err != nil {
		t.Fatalf("cutover after catch-up: %v", err)
	}
	if manCutover.Epoch != 2 || manCutover.OwnerVM != "vm-2" || manCutover.Seq != 1 {
		t.Fatalf("unexpected manifest after cutover: %+v", manCutover)
	}
	if err := vm2.Activate(manCutover.Epoch); err != nil {
		t.Fatalf("activate vm-2: %v", err)
	}

	// Concurrent save from VM1 was NOT lost, and VM2 can commit seq=2 on top of it.
	if got := h.reportTitles(vm2); !reflect.DeepEqual(got, []string{"genesis-report", "concurrent-save"}) {
		t.Fatalf("vm2 rows after catch-up = %v, want [genesis-report concurrent-save]", got)
	}
	if _, err := vm2.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'after-catchup')`); err != nil {
		t.Fatalf("vm2 exec: %v", err)
	}
	r2, err := vm2.Save(ctx, "op-after-catchup-seq2")
	if err != nil {
		t.Fatalf("vm2 save seq=2: %v", err)
	}
	if r2.Seq != 2 || r2.ParentDigest != r1.Digest {
		t.Fatalf("unexpected r2: %+v", r2)
	}
}

// TestFailedStagingAbortsCleanlyAndKeepsOriginalHealthy verifies CoverFailedHandoffKeepsOriginal.
func TestFailedStagingAbortsCleanlyAndKeepsOriginalHealthy(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-abort-staging", 24*time.Hour)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)

	if _, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-2",
		OfferedBlob: h.genesisBlob,
	}); err != nil {
		t.Fatalf("stage vm-2: %v", err)
	}

	// Second concurrent staging attempt must fail while vm-2 holds the staging slot.
	if _, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-3",
		OfferedBlob: h.genesisBlob,
	}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists for overlapping staging, got: %v", err)
	}

	// VM2 fails startup and is aborted.
	if err := h.manifest.AbortStaging(ctx, h.particleID, "vm-2"); err != nil {
		t.Fatalf("abort staging: %v", err)
	}
	if _, hasStaging, err := h.manifest.ReadStaging(ctx, h.particleID); err != nil || hasStaging {
		t.Fatalf("expected staging cleared, got hasStaging=%v err=%v", hasStaging, err)
	}

	// Original VM1 keeps Epoch=1 and commits uninterrupted.
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'original-survives')`); err != nil {
		t.Fatalf("vm1 exec: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-orig-seq1")
	if err != nil {
		t.Fatalf("vm1 save after aborted staging: %v", err)
	}
	if r1.Seq != 1 || r1.Epoch != 1 || r1.OwnerVM != "vm-1" {
		t.Fatalf("unexpected receipt: %+v", r1)
	}
}

// TestAbruptCrashHostileRollbackBlockedAndRecovery verifies CoverCrashRestoreAndRollbackBlocked:
//   - VM1 commits seq=1 durably, then performs a dirty uncommitted local SQLite edit and crashes.
//   - Control plane fences lost owner (Epoch 1 -> 2, OwnerVM = "").
//   - Hostile EC2 host enumerates ImmutableStore.ListVersions and replays seq=0 -> ErrRollbackDetected!
//   - Recovery VM2 loads seq=1, stages, cuts over (Epoch 2 -> 3), verifies committed row survived
//     while dirty uncommitted edit vanished, and commits seq=2 in the recovered epoch.
func TestAbruptCrashHostileRollbackBlockedAndRecovery(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-crash", 24*time.Hour)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)

	// 1. Committed durable write (seq=1).
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'durable-committed')`); err != nil {
		t.Fatalf("vm1 exec committed: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-durable-seq1")
	if err != nil {
		t.Fatalf("vm1 save seq=1: %v", err)
	}

	// 2. Dirty uncommitted write in VM1's ephemeral SQLite, followed by abrupt crash!
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r_dirty', 'uncommitted-lost')`); err != nil {
		t.Fatalf("vm1 exec dirty: %v", err)
	}
	if err := vm1.Crash(); err != nil {
		t.Fatalf("vm1 crash: %v", err)
	}
	if _, err := vm1.Save(ctx, "op-after-crash"); !errors.Is(err, ErrVMCrashed) {
		t.Fatalf("expected ErrVMCrashed after crash, got: %v", err)
	}

	// 3. Control plane fences crashed owner.
	fencedMan, err := h.manifest.FenceOwner(ctx, h.particleID, "ec2 host failure")
	if err != nil {
		t.Fatalf("fence owner: %v", err)
	}
	if fencedMan.Epoch != 2 || fencedMan.OwnerVM != "" || fencedMan.Seq != 1 {
		t.Fatalf("unexpected manifest after fence: %+v", fencedMan)
	}

	// 4. Hostile EC2 host lists retained immutable snapshots and replays older valid seq=0!
	versions := h.store.ListVersions(h.particleID)
	if len(versions) < 2 {
		t.Fatalf("expected at least 2 retained versions, got %d", len(versions))
	}
	var staleBlob, headBlob BlobRecord
	for _, b := range versions {
		if b.Seq == 0 {
			staleBlob = b
		}
		if b.Seq == 1 && b.VersionID == r1.VersionID {
			headBlob = b
		}
	}
	if staleBlob.VersionID == "" || headBlob.VersionID == "" {
		t.Fatalf("failed to locate seq=0 and seq=1 blobs in ListVersions")
	}
	if _, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-2",
		OfferedBlob: staleBlob,
	}); !errors.Is(err, ErrRollbackDetected) {
		t.Fatalf("expected ErrRollbackDetected on hostile stale S3 replay, got: %v", err)
	}

	// Also verify tampered ciphertext offered at head is rejected with ErrBlobCorrupted.
	tampered := headBlob.clone()
	tampered.Ciphertext[len(tampered.Ciphertext)-1] ^= 0x01
	if _, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-2",
		OfferedBlob: tampered,
	}); !errors.Is(err, ErrBlobCorrupted) {
		t.Fatalf("expected ErrBlobCorrupted on tampered blob, got: %v", err)
	}

	// 5. Honest recovery loads verified head (seq=1), stages, and cuts over to Epoch=3.
	if _, err := h.manifest.StageReplacement(ctx, StageRequest{
		ParticleID:  h.particleID,
		VMID:        "vm-2",
		OfferedBlob: headBlob,
	}); err != nil {
		t.Fatalf("stage recovery vm-2: %v", err)
	}
	restoredMan, err := h.manifest.CutoverHandoff(ctx, h.particleID, "vm-2")
	if err != nil {
		t.Fatalf("cutover recovery vm-2: %v", err)
	}
	if restoredMan.Epoch != 3 || restoredMan.OwnerVM != "vm-2" || restoredMan.Seq != 1 {
		t.Fatalf("unexpected restored manifest: %+v", restoredMan)
	}

	vm2 := h.openVM("vm-2", restoredMan.Epoch, headBlob, nil)
	// Committed write survived; uncommitted dirty edit was lost on crash.
	if got := h.reportTitles(vm2); !reflect.DeepEqual(got, []string{"genesis-report", "durable-committed"}) {
		t.Fatalf("recovered rows = %v, want [genesis-report durable-committed]", got)
	}

	// 6. Subsequent commit in the recovered epoch succeeds.
	if _, err := vm2.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'post-crash-commit')`); err != nil {
		t.Fatalf("vm2 exec: %v", err)
	}
	r2, err := vm2.Save(ctx, "op-post-crash-seq2")
	if err != nil {
		t.Fatalf("vm2 save seq=2: %v", err)
	}
	if r2.Seq != 2 || r2.Epoch != 3 || r2.ParentDigest != r1.Digest {
		t.Fatalf("unexpected post-crash receipt: %+v", r2)
	}
}

// TestIdempotentOpIDRetryAfterLostAck verifies both end-to-end VM retry after a
// simulated dropped response AND rejection of conflicting OpID reuse.
func TestIdempotentOpIDRetryAfterLostAck(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-idempotent", 24*time.Hour)

	errNetworkDrop := errors.New("simulated network timeout after server commit")
	var dropOnce atomic.Bool
	dropOnce.Store(true)
	var firstServerReceipt CommitReceipt

	flakyCommit := func(ctx context.Context, req CommitRequest) (CommitReceipt, error) {
		receipt, err := h.manifest.CommitWrite(ctx, req)
		if err != nil {
			return CommitReceipt{}, err
		}
		if dropOnce.CompareAndSwap(true, false) {
			firstServerReceipt = receipt
			return CommitReceipt{}, errNetworkDrop
		}
		return receipt, nil
	}

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, flakyCommit)
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'idempotent-row')`); err != nil {
		t.Fatalf("vm1 exec: %v", err)
	}

	// First Save commits on ManifestService, but caller loses the acknowledgment.
	if _, err := vm1.Save(ctx, "op-lost-ack-1"); !errors.Is(err, errNetworkDrop) {
		t.Fatalf("expected simulated network drop, got: %v", err)
	}
	// Manifest already durably committed seq=1, while VM1 has not yet updated its local head.
	if _, seq, _, _ := vm1.Head(); seq != 0 {
		t.Fatalf("expected VM local head to stay at seq=0 before ack, got seq=%d", seq)
	}

	// Retrying Save with the same OpID recovers the exact original CommitReceipt!
	retryReceipt, err := vm1.Save(ctx, "op-lost-ack-1")
	if err != nil {
		t.Fatalf("retry save with same op_id: %v", err)
	}
	if !retryReceipt.AlreadyCommitted {
		t.Fatalf("expected AlreadyCommitted=true on retry, got false")
	}
	expected := firstServerReceipt
	expected.AlreadyCommitted = true
	if retryReceipt != expected {
		t.Fatalf("retry receipt mismatch:\n got: %+v\nwant: %+v", retryReceipt, expected)
	}

	// VM1's local head is now synchronized to seq=1 and can commit seq=2 cleanly.
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'follow-up')`); err != nil {
		t.Fatalf("vm1 exec seq=2: %v", err)
	}
	r2, err := vm1.Save(ctx, "op-seq2")
	if err != nil {
		t.Fatalf("vm1 save seq=2: %v", err)
	}
	if r2.Seq != 2 || r2.AlreadyCommitted {
		t.Fatalf("unexpected r2: %+v", r2)
	}

	// Reusing an existing OpID with different parameters MUST fail with ErrOpIDConflict.
	if _, err := h.manifest.CommitWrite(ctx, CommitRequest{
		ParticleID:   h.particleID,
		VMID:         "vm-1",
		Epoch:        1,
		ParentSeq:    1,
		ParentDigest: firstServerReceipt.Digest,
		NewSeq:       2,
		NewDigest:    r2.Digest,
		VersionID:    r2.VersionID,
		KeyID:        r2.KeyID,
		OpID:         "op-lost-ack-1",
	}); !errors.Is(err, ErrOpIDConflict) {
		t.Fatalf("expected ErrOpIDConflict when reusing OpID with different commit, got: %v", err)
	}

	// Even after VM1 is later fenced by FenceOwner, retrying the exact already-committed
	// OpID from Epoch 1 still returns the original CommitReceipt (AlreadyCommitted=true),
	// whereas any NEW write from fenced VM1 fails with ErrFenced.
	if _, err := h.manifest.FenceOwner(ctx, h.particleID, "network partition"); err != nil {
		t.Fatalf("fence owner: %v", err)
	}
	lateRetry, err := h.manifest.CommitWrite(ctx, CommitRequest{
		ParticleID:   h.particleID,
		VMID:         "vm-1",
		Epoch:        1,
		ParentSeq:    0,
		ParentDigest: h.genesisBlob.Digest,
		NewSeq:       1,
		NewDigest:    firstServerReceipt.Digest,
		VersionID:    firstServerReceipt.VersionID,
		KeyID:        firstServerReceipt.KeyID,
		OpID:         "op-lost-ack-1",
	})
	if err != nil || !lateRetry.AlreadyCommitted || lateRetry.Digest != firstServerReceipt.Digest {
		t.Fatalf("expected idempotent replay to succeed even after later fence, got receipt=%+v err=%v", lateRetry, err)
	}
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r3', 'partition-zombie')`); err != nil {
		t.Fatalf("zombie exec after partition fence: %v", err)
	}
	if _, err := vm1.Save(ctx, "op-partition-zombie"); !errors.Is(err, ErrFenced) {
		t.Fatalf("expected ErrFenced for partitioned zombie new write, got: %v", err)
	}
}

// TestSeparateAuthorityOperatorRestoreAndObjectLock verifies:
//   - Report inserted in seq=1 and deleted in seq=2.
//   - Unauthorized, unsigned, wrong-role, wrong-scope, and expired callers are rejected with ErrRecoveryUnauthorized.
//   - Authorized separate-role OperatorRestore recovers seq=1 under brand-new seq=3,
//     fresh data key, ParentDigest=seq2.Digest, Epoch++, OwnerVM="vm-restored",
//     and records SourceRevision=1 in both manifests and commits.
//   - Old VM1 is fenced; new VM sees the recovered report.
//   - Object Lock blocks unauthorized deletion, blocks deletion while now < RetentionUntil,
//     blocks deletion while LegalHold == true even after retention expires, and permits
//     authorized deletion once retention expires and legal hold is cleared.
func TestSeparateAuthorityOperatorRestoreAndObjectLock(t *testing.T) {
	ctx := t.Context()
	retention := 7 * 24 * time.Hour
	h := newTestHarness(t, "particle-restore", retention)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)

	// seq=1: insert confidential report.
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r_secret', 'confidential-q4')`); err != nil {
		t.Fatalf("insert confidential report: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-insert-secret")
	if err != nil {
		t.Fatalf("save seq=1: %v", err)
	}

	// seq=2: accidentally delete confidential report.
	if _, err := vm1.Exec(ctx, `DELETE FROM reports WHERE id = 'r_secret'`); err != nil {
		t.Fatalf("delete confidential report: %v", err)
	}
	r2, err := vm1.Save(ctx, "op-delete-secret")
	if err != nil {
		t.Fatalf("save seq=2: %v", err)
	}
	if got := h.reportTitles(vm1); !reflect.DeepEqual(got, []string{"genesis-report"}) {
		t.Fatalf("vm1 rows after delete = %v, want [genesis-report]", got)
	}

	resealFn := MakeResealFunc(h.keys, 0)

	// Unauthorized restore attempts MUST fail with ErrRecoveryUnauthorized.
	rogueRole, err := NewRecoveryRole()
	if err != nil {
		t.Fatalf("new rogue role: %v", err)
	}
	unauthorizedCases := []struct {
		name string
		auth RecoveryAuthority
		opID string
	}{
		{
			name: "unsigned_writer_or_router",
			auth: RecoveryAuthority{
				OperatorID: "router-process",
				ParticleID: h.particleID,
				TargetSeq:  1,
				NewOwnerVM: "vm-restored",
				OpID:       "op-unauth-unsigned_writer_or_router",
				Reason:     "unauthorized",
				ExpiresAt:  h.currentTime().Add(time.Hour),
			},
		},
		{
			name: "wrong_signing_role",
			auth: rogueRole.IssueRecoveryAuthority("attacker", h.particleID, 1, "vm-restored", "op-unauth-wrong_signing_role", "forged", h.currentTime().Add(time.Hour)),
		},
		{
			name: "wrong_target_seq_scope",
			auth: h.recoveryRole.IssueRecoveryAuthority("ops-alice", h.particleID, 0, "vm-restored", "op-unauth-wrong_target_seq_scope", "scoped to seq 0", h.currentTime().Add(time.Hour)),
		},
		{
			name: "wrong_new_owner_vm_scope",
			auth: h.recoveryRole.IssueRecoveryAuthority("ops-alice", h.particleID, 1, "vm-other", "op-unauth-wrong_new_owner_vm_scope", "scoped to vm-other", h.currentTime().Add(time.Hour)),
		},
		{
			name: "wrong_op_id_scope",
			auth: h.recoveryRole.IssueRecoveryAuthority("ops-alice", h.particleID, 1, "vm-restored", "op-different", "scoped to different op_id", h.currentTime().Add(time.Hour)),
		},
		{
			name: "expired_authority",
			auth: h.recoveryRole.IssueRecoveryAuthority("ops-alice", h.particleID, 1, "vm-restored", "op-unauth-expired_authority", "expired", h.currentTime().Add(-time.Minute)),
		},
	}
	for _, tc := range unauthorizedCases {
		t.Run(tc.name, func(t *testing.T) {
			opID := tc.opID
			if opID == "" {
				opID = "op-unauth-" + tc.name
			}
			if _, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
				ParticleID:   h.particleID,
				TargetSeq:    1,
				NewOwnerVM:   "vm-restored",
				RecoveryAuth: tc.auth,
				ResealFn:     resealFn,
				OpID:         opID,
			}); !errors.Is(err, ErrRecoveryUnauthorized) {
				t.Fatalf("expected ErrRecoveryUnauthorized for %s, got: %v", tc.name, err)
			}
		})
	}

	// Authorized separate-role OperatorRestore targeting seq=1.
	validAuth := h.recoveryRole.IssueRecoveryAuthority(
		"ops-alice",
		h.particleID,
		1,
		"vm-restored",
		"op-restore-inc402",
		"INC-402 recover accidentally deleted report",
		h.currentTime().Add(time.Hour),
	)
	restoreReceipt, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
		ParticleID:   h.particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-restored",
		RecoveryAuth: validAuth,
		ResealFn:     resealFn,
		OpID:         "op-restore-inc402",
	})
	if err != nil {
		t.Fatalf("authorized OperatorRestore failed: %v", err)
	}
	if restoreReceipt.Seq != 3 ||
		restoreReceipt.Epoch != 2 ||
		restoreReceipt.OwnerVM != "vm-restored" ||
		restoreReceipt.ParentDigest != r2.Digest ||
		!restoreReceipt.HasSourceRevision ||
		restoreReceipt.SourceRevision != 1 ||
		restoreReceipt.KeyID == r1.KeyID ||
		restoreReceipt.KeyID == r2.KeyID ||
		restoreReceipt.VersionID == r1.VersionID ||
		restoreReceipt.Digest == r1.Digest {
		t.Fatalf("restore receipt violated invariants: %+v (r1=%+v r2=%+v)", restoreReceipt, r1, r2)
	}

	// Verify SourceRevision recorded in BOTH manifests and commits!
	man, err := h.manifest.ReadManifest(ctx, h.particleID)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if !man.HasSourceRevision || man.SourceRevision != 1 || man.Seq != 3 || man.Epoch != 2 || man.OwnerVM != "vm-restored" {
		t.Fatalf("manifest missing restore metadata: %+v", man)
	}
	commits, err := h.manifest.ListCommits(ctx, h.particleID)
	if err != nil {
		t.Fatalf("list commits: %v", err)
	}
	if len(commits) != 4 {
		t.Fatalf("expected 4 commits (seq 0..3), got %d", len(commits))
	}
	lastCommit := commits[3]
	if !lastCommit.HasSourceRevision || lastCommit.SourceRevision != 1 || lastCommit.ParentDigest != r2.Digest {
		t.Fatalf("commit audit record missing restore provenance: %+v", lastCommit)
	}

	// Verify restored VM opens the brand-new seq=3 blob with the fresh DEK and recovers the deleted row!
	restoredBlob, err := h.store.GetObject(h.particleID, restoreReceipt.VersionID)
	if err != nil {
		t.Fatalf("get restored blob: %v", err)
	}
	vmRestored := h.openVM("vm-restored", restoreReceipt.Epoch, restoredBlob, nil)
	if got := h.reportTitles(vmRestored); !reflect.DeepEqual(got, []string{"genesis-report", "confidential-q4"}) {
		t.Fatalf("restored rows = %v, want [genesis-report confidential-q4]", got)
	}

	// Verify old VM1 was fenced by OperatorRestore!
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r_late', 'post-restore-zombie')`); err != nil {
		t.Fatalf("vm1 exec: %v", err)
	}
	if _, err := vm1.Save(ctx, "op-zombie-post-restore"); !errors.Is(err, ErrFenced) {
		t.Fatalf("expected ErrFenced for old VM after restore, got: %v", err)
	}

	// Verify OperatorRestore OpID idempotency (lost ack retry returns exact original receipt).
	restoreRetry, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
		ParticleID:   h.particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-restored",
		RecoveryAuth: validAuth,
		ResealFn:     resealFn,
		OpID:         "op-restore-inc402",
	})
	if err != nil || !restoreRetry.AlreadyCommitted || restoreRetry.Seq != restoreReceipt.Seq || restoreRetry.Digest != restoreReceipt.Digest || !restoreRetry.HasSourceRevision || restoreRetry.SourceRevision != 1 {
		t.Fatalf("expected idempotent restore replay, got receipt=%+v err=%v", restoreRetry, err)
	}

	// Reusing the valid token before expiry with a different NewOwnerVM or OpID MUST fail.
	if _, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
		ParticleID:   h.particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-hijacked",
		RecoveryAuth: validAuth,
		ResealFn:     resealFn,
		OpID:         "op-restore-inc402",
	}); !errors.Is(err, ErrRecoveryUnauthorized) {
		t.Fatalf("expected ErrRecoveryUnauthorized redirecting token to different NewOwnerVM, got: %v", err)
	}
	if _, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
		ParticleID:   h.particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-restored",
		RecoveryAuth: validAuth,
		ResealFn:     resealFn,
		OpID:         "op-restore-inc402-replay",
	}); !errors.Is(err, ErrRecoveryUnauthorized) {
		t.Fatalf("expected ErrRecoveryUnauthorized reusing token with different OpID, got: %v", err)
	}
	tamperedAuth := validAuth
	tamperedAuth.OpID = "op-restore-inc402-tampered"
	if _, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
		ParticleID:   h.particleID,
		TargetSeq:    1,
		NewOwnerVM:   "vm-restored",
		RecoveryAuth: tamperedAuth,
		ResealFn:     resealFn,
		OpID:         tamperedAuth.OpID,
	}); !errors.Is(err, ErrRecoveryUnauthorized) {
		t.Fatalf("expected ErrRecoveryUnauthorized for tampered OpID in token, got: %v", err)
	}

	// Verify OperatorRestore to genesis (TargetSeq = 0) unambiguously sets HasSourceRevision=true, SourceRevision=0.
	genesisAuth := h.recoveryRole.IssueRecoveryAuthority(
		"ops-alice",
		h.particleID,
		0,
		"vm-genesis-restored",
		"op-restore-genesis",
		"INC-403 restore to genesis",
		h.currentTime().Add(time.Hour),
	)
	genesisRestore, err := h.manifest.OperatorRestore(ctx, RestoreRequest{
		ParticleID:   h.particleID,
		TargetSeq:    0,
		NewOwnerVM:   "vm-genesis-restored",
		RecoveryAuth: genesisAuth,
		ResealFn:     resealFn,
		OpID:         "op-restore-genesis",
	})
	if err != nil {
		t.Fatalf("restore to genesis failed: %v", err)
	}
	if genesisRestore.Seq != 4 || !genesisRestore.HasSourceRevision || genesisRestore.SourceRevision != 0 || genesisRestore.ParentDigest != restoreReceipt.Digest {
		t.Fatalf("unexpected genesis restore receipt: %+v", genesisRestore)
	}
	genRestoredBlob, err := h.store.GetObject(h.particleID, genesisRestore.VersionID)
	if err != nil {
		t.Fatalf("get genesis-restored blob: %v", err)
	}
	vmGenRestored := h.openVM("vm-genesis-restored", genesisRestore.Epoch, genRestoredBlob, nil)
	if got := h.reportTitles(vmGenRestored); !reflect.DeepEqual(got, []string{"genesis-report"}) {
		t.Fatalf("genesis-restored rows = %v, want [genesis-report]", got)
	}

	// Verify Object Lock retention & legal hold semantics on ImmutableStore.
	// 1. Unauthorized deletion rejected.
	if err := h.store.DeleteObject(h.particleID, r1.VersionID, DeleteAuthority{}); !errors.Is(err, ErrDeleteUnauthorized) {
		t.Fatalf("expected ErrDeleteUnauthorized without token, got: %v", err)
	}

	// 2. Authorized deletion rejected while now < RetentionUntil.
	delAuth := h.deleteRole.IssueDeleteAuthority("storage-admin", h.particleID, r1.VersionID, "cleanup", h.currentTime().Add(30*24*time.Hour))
	if err := h.store.DeleteObject(h.particleID, r1.VersionID, delAuth); !errors.Is(err, ErrRetentionActive) {
		t.Fatalf("expected ErrRetentionActive during retention window, got: %v", err)
	}

	// 3. Place LegalHold, advance past RetentionUntil: deletion STILL blocked!
	if err := h.store.SetLegalHold(h.particleID, r1.VersionID, true, delAuth); err != nil {
		t.Fatalf("set legal hold: %v", err)
	}
	h.advanceClock(retention + time.Hour)
	if err := h.store.DeleteObject(h.particleID, r1.VersionID, delAuth); !errors.Is(err, ErrRetentionActive) {
		t.Fatalf("expected ErrRetentionActive under legal hold even after retention expiry, got: %v", err)
	}

	// 4. Clear LegalHold after retention expiry: authorized deletion now succeeds.
	if err := h.store.SetLegalHold(h.particleID, r1.VersionID, false, delAuth); err != nil {
		t.Fatalf("clear legal hold: %v", err)
	}
	if err := h.store.DeleteObject(h.particleID, r1.VersionID, delAuth); err != nil {
		t.Fatalf("expected authorized delete after retention & legal hold cleared, got: %v", err)
	}
	if _, err := h.store.GetObject(h.particleID, r1.VersionID); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("expected ErrBlobNotFound after deletion, got: %v", err)
	}
}

// TestImmutableStoreImmutabilityAndIntegrityChecks verifies write-once semantics,
// digest conflict rejection, read-time corruption detection, and AES-GCM AAD binding.
func TestImmutableStoreImmutabilityAndIntegrityChecks(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-immut", time.Hour)

	// Cannot overwrite an existing VersionID.
	if _, err := h.store.PutObject(h.genesisBlob); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists overwriting VersionID, got: %v", err)
	}

	// Cannot store the same ciphertext/digest under a different VersionID.
	dupDigest := h.genesisBlob.clone()
	dupDigest.VersionID = "different-version-id"
	if _, err := h.store.PutObject(dupDigest); !errors.Is(err, ErrDigestConflict) {
		t.Fatalf("expected ErrDigestConflict for duplicate digest, got: %v", err)
	}

	// Cannot store mismatched digest vs ciphertext.
	badDigest := h.genesisBlob.clone()
	badDigest.VersionID = "bad-digest-ver"
	badDigest.Digest = "0000000000000000000000000000000000000000000000000000000000000000"
	if _, err := h.store.PutObject(badDigest); !errors.Is(err, ErrDigestConflict) {
		t.Fatalf("expected ErrDigestConflict for wrong digest, got: %v", err)
	}

	// AES-GCM AAD binds (particleID, seq, parentDigest): modifying any field fails decryption.
	if _, err := OpenSQLiteBytes("other-particle", 0, "", h.genesisDEK, h.genesisBlob.Ciphertext); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed for wrong particleID AAD, got: %v", err)
	}
	if _, err := OpenSQLiteBytes(h.particleID, 1, "", h.genesisDEK, h.genesisBlob.Ciphertext); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed for wrong seq AAD, got: %v", err)
	}
	if _, err := OpenSQLiteBytes(h.particleID, 0, h.genesisBlob.Digest, h.genesisDEK, h.genesisBlob.Ciphertext); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed for wrong parentDigest AAD, got: %v", err)
	}

	// CommitWrite rejects blobs not yet durably uploaded to ImmutableStore (CheckBlobDurable).
	if _, err := h.manifest.CommitWrite(ctx, CommitRequest{
		ParticleID:   h.particleID,
		VMID:         "vm-1",
		Epoch:        1,
		ParentSeq:    0,
		ParentDigest: h.genesisBlob.Digest,
		NewSeq:       1,
		NewDigest:    h.genesisBlob.Digest,
		VersionID:    "non-existent-blob",
		KeyID:        "missing-key",
		OpID:         "op-missing-blob",
	}); !errors.Is(err, ErrBlobNotDurable) {
		t.Fatalf("expected ErrBlobNotDurable, got: %v", err)
	}

	// Read-time SHA-256 verification detects storage corruption.
	if !h.store.corruptForTest(h.particleID, h.genesisBlob.VersionID) {
		t.Fatalf("failed to corrupt stored blob for test")
	}
	if _, err := h.store.GetObject(h.particleID, h.genesisBlob.VersionID); !errors.Is(err, ErrBlobCorrupted) {
		t.Fatalf("expected ErrBlobCorrupted after bitflip, got: %v", err)
	}
}

// TestManifestPersistenceAcrossReopen verifies SQLite EXCLUSIVE + FULL durability
// preserves manifests, commit audit logs, and staging state across service restarts.
func TestManifestPersistenceAcrossReopen(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-persist", time.Hour)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'persisted')`); err != nil {
		t.Fatalf("exec: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-persist-1")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := h.manifest.Close(); err != nil {
		t.Fatalf("close manifest: %v", err)
	}

	reopened, err := OpenManifestService(h.dbPath, h.store, WithRecoveryRole(h.recoveryRole))
	if err != nil {
		t.Fatalf("reopen manifest: %v", err)
	}
	h.manifest = reopened

	man, err := reopened.ReadManifest(ctx, h.particleID)
	if err != nil {
		t.Fatalf("read manifest after reopen: %v", err)
	}
	if man.Seq != 1 || man.Digest != r1.Digest || man.VersionID != r1.VersionID || man.Epoch != 1 {
		t.Fatalf("manifest mismatch after reopen: %+v", man)
	}
	commits, err := reopened.ListCommits(ctx, h.particleID)
	if err != nil {
		t.Fatalf("list commits after reopen: %v", err)
	}
	if len(commits) != 2 || commits[1].OpID != "op-persist-1" {
		t.Fatalf("commits mismatch after reopen: %+v", commits)
	}
}

// TestConcurrentSingleWriterLinearityStress runs many goroutines racing on
// commits, zombies, handoffs, retries, and reads under -race, then verifies
// strict single-writer linearity, zero forks, monotonic epochs, and blob durability.
func TestConcurrentSingleWriterLinearityStress(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-stress", 24*time.Hour)

	const (
		numWriterGoroutines = 6
		attemptsPerWriter   = 15
	)

	var (
		wg               sync.WaitGroup
		committedWrites  atomic.Int64
		fencedRejections atomic.Int64
		staleRejections  atomic.Int64
		handoffSuccesses atomic.Int64
	)

	// Upload helper creating a genuine encrypted SQLite blob chained to (parentSeq, parentDigest).
	makeAndUploadBlob := func(seq int64, parentDigest, tag string) (BlobRecord, error) {
		keyID, dek, err := h.keys.Generate(fmt.Sprintf("stress-%s-%d", tag, seq))
		if err != nil {
			return BlobRecord{}, err
		}
		// Decrypt genesis SQLite bytes as valid SQLite payload and re-encrypt with unique AAD & key.
		plainGenesis, err := OpenSQLiteBytes(h.particleID, 0, "", h.genesisDEK, h.genesisBlob.Ciphertext)
		if err != nil {
			return BlobRecord{}, err
		}
		ct, err := SealSQLiteBytes(h.particleID, seq, parentDigest, dek, plainGenesis)
		if err != nil {
			return BlobRecord{}, err
		}
		verSuffix, err := randomHex(6)
		if err != nil {
			return BlobRecord{}, err
		}
		return h.store.PutObject(BlobRecord{
			ParticleID:   h.particleID,
			VersionID:    fmt.Sprintf("stress-v%d-%s-%s", seq, tag, verSuffix),
			Seq:          seq,
			Digest:       sha256Hex(ct),
			ParentDigest: parentDigest,
			KeyID:        keyID,
			Ciphertext:   ct,
		})
	}

	// Competing writer goroutines (some hold current owner/epoch, others act as stale zombies).
	for w := 0; w < numWriterGoroutines; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < attemptsPerWriter; i++ {
				man, err := h.manifest.ReadManifest(ctx, h.particleID)
				if err != nil {
					t.Errorf("read manifest: %v", err)
					return
				}
				// Half the workers impersonate the current owner; half simulate stale zombies.
				vmID := man.OwnerVM
				epoch := man.Epoch
				if workerID%2 == 1 {
					vmID = fmt.Sprintf("zombie-%d", workerID)
					if epoch > 1 {
						epoch--
					}
				}
				if vmID == "" {
					vmID = "vm-1"
				}

				blob, err := makeAndUploadBlob(man.Seq+1, man.Digest, fmt.Sprintf("w%d-i%d", workerID, i))
				if err != nil {
					t.Errorf("upload blob: %v", err)
					return
				}
				req := CommitRequest{
					ParticleID:   h.particleID,
					VMID:         vmID,
					Epoch:        epoch,
					ParentSeq:    man.Seq,
					ParentDigest: man.Digest,
					NewSeq:       man.Seq + 1,
					NewDigest:    blob.Digest,
					VersionID:    blob.VersionID,
					KeyID:        blob.KeyID,
					OpID:         fmt.Sprintf("op-w%d-i%d-%s", workerID, i, blob.VersionID),
				}
				receipt, err := h.manifest.CommitWrite(ctx, req)
				if err == nil {
					committedWrites.Add(1)
					// Immediately exercise idempotent retry under concurrency.
					retry, retryErr := h.manifest.CommitWrite(ctx, req)
					if retryErr != nil || !retry.AlreadyCommitted || retry.Digest != receipt.Digest || retry.Seq != receipt.Seq {
						t.Errorf("idempotent retry failed: retry=%+v err=%v", retry, retryErr)
						return
					}
				} else if errors.Is(err, ErrFenced) {
					fencedRejections.Add(1)
				} else if errors.Is(err, ErrParentMismatch) {
					staleRejections.Add(1)
				} else {
					t.Errorf("unexpected commit error: %v", err)
					return
				}
			}
		}(w)
	}

	// Concurrent handoff orchestrator racing with writers.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for round := 0; round < 20; round++ {
			nextVM := fmt.Sprintf("vm-handoff-%d", round)
			staged := false
			for attempt := 0; attempt < 5; attempt++ {
				man, err := h.manifest.ReadManifest(ctx, h.particleID)
				if err != nil {
					t.Errorf("handoff read manifest: %v", err)
					return
				}
				headBlob, err := h.store.GetObject(h.particleID, man.VersionID)
				if err != nil {
					t.Errorf("handoff get head blob: %v", err)
					return
				}
				_, err = h.manifest.StageReplacement(ctx, StageRequest{
					ParticleID:  h.particleID,
					VMID:        nextVM,
					OfferedBlob: headBlob,
				})
				if err == nil {
					staged = true
					break
				}
				if errors.Is(err, ErrRollbackDetected) || errors.Is(err, ErrAlreadyExists) {
					continue
				}
				t.Errorf("unexpected stage error: %v", err)
				return
			}
			if !staged {
				continue
			}
			// Try cutover; if writer advanced in the meantime, catch up or abort.
			for try := 0; try < 5; try++ {
				if _, err := h.manifest.CutoverHandoff(ctx, h.particleID, nextVM); err == nil {
					handoffSuccesses.Add(1)
					break
				} else if errors.Is(err, ErrStaleCutover) {
					latest, rErr := h.manifest.ReadManifest(ctx, h.particleID)
					if rErr != nil {
						t.Errorf("catchup read manifest: %v", rErr)
						return
					}
					latestBlob, gErr := h.store.GetObject(h.particleID, latest.VersionID)
					if gErr != nil {
						t.Errorf("catchup get blob: %v", gErr)
						return
					}
					if _, cErr := h.manifest.CatchUpStaging(ctx, h.particleID, nextVM, latestBlob); cErr != nil && !errors.Is(cErr, ErrRollbackDetected) {
						t.Errorf("unexpected catchup error: %v", cErr)
						return
					}
				} else {
					t.Errorf("unexpected cutover error: %v", err)
					return
				}
			}
			_ = h.manifest.AbortStaging(ctx, h.particleID, nextVM)
		}
	}()

	wg.Wait()

	// Verify post-stress linearizability invariants matching SingleWriterRollback.tla!
	finalMan, err := h.manifest.ReadManifest(ctx, h.particleID)
	if err != nil {
		t.Fatalf("read final manifest: %v", err)
	}
	commits, err := h.manifest.ListCommits(ctx, h.particleID)
	if err != nil {
		t.Fatalf("list final commits: %v", err)
	}
	if int64(len(commits)) != finalMan.Seq+1 {
		t.Fatalf("commit history length %d != finalMan.Seq+1 (%d)", len(commits), finalMan.Seq+1)
	}
	if committedWrites.Load() != finalMan.Seq {
		t.Fatalf("committed write count %d != finalMan.Seq %d", committedWrites.Load(), finalMan.Seq)
	}
	if fencedRejections.Load() == 0 {
		t.Fatalf("expected zombie writers to be fenced at least once during stress test")
	}

	// Verify NoForkOrSplitBrain, monotonic epochs, and ManifestPointsToDurableBlob.
	for i, c := range commits {
		if c.Seq != int64(i) {
			t.Fatalf("commit %d has non-contiguous seq %d", i, c.Seq)
		}
		if i == 0 {
			if c.ParentDigest != "" || c.Digest != h.genesisBlob.Digest {
				t.Fatalf("invalid genesis commit: %+v", c)
			}
		} else {
			prev := commits[i-1]
			if c.ParentDigest != prev.Digest {
				t.Fatalf("commit seq=%d parentDigest %s != prev digest %s (fork detected!)", c.Seq, c.ParentDigest, prev.Digest)
			}
			if c.Epoch < prev.Epoch {
				t.Fatalf("commit seq=%d epoch %d regressed below prev epoch %d", c.Seq, c.Epoch, prev.Epoch)
			}
		}
		blob, err := h.store.GetObject(h.particleID, c.VersionID)
		if err != nil {
			t.Fatalf("committed seq=%d blob %q not durable: %v", c.Seq, c.VersionID, err)
		}
		if blob.Digest != c.Digest || blob.Seq != c.Seq || blob.ParentDigest != c.ParentDigest {
			t.Fatalf("committed seq=%d blob metadata mismatch: blob=%+v commit=%+v", c.Seq, blob, c)
		}
	}

	last := commits[len(commits)-1]
	if finalMan.Seq != last.Seq || finalMan.Digest != last.Digest || finalMan.VersionID != last.VersionID || finalMan.Epoch < last.Epoch {
		t.Fatalf("final manifest %+v does not match last commit %+v", finalMan, last)
	}

	t.Logf("stress summary: seq=%d epoch=%d commits=%d handoffs=%d fenced=%d parent_mismatch=%d",
		finalMan.Seq, finalMan.Epoch, committedWrites.Load(), handoffSuccesses.Load(), fencedRejections.Load(), staleRejections.Load())
}

// TestOpenEncryptedSQLiteVMRequiresKeyStore verifies OpenEncryptedSQLiteVM
// rejects a nil KeyStore so Save can never seal a head with an unregistered DEK.
func TestOpenEncryptedSQLiteVMRequiresKeyStore(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-nil-keys", time.Hour)

	_, err := OpenEncryptedSQLiteVM(ctx, VMConfig{
		ParticleID: h.particleID,
		VMID:       "vm-no-keys",
		Epoch:      1,
		Store:      h.store,
		Manifest:   h.manifest,
		Keys:       nil,
	}, h.genesisBlob, h.genesisDEK)
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("OpenEncryptedSQLiteVM with nil Keys: got %v, want ErrInvalidInput", err)
	}
}

// TestOpIDScopedPerParticle verifies commits.op_id uniqueness and idempotency
// lookups are scoped per particle so one particle cannot squat another's op_id
// or block InitParticle via "genesis:<other>".
func TestOpIDScopedPerParticle(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-a", time.Hour)

	vmA := h.openVM("vm-1", 1, h.genesisBlob, nil)
	if _, err := vmA.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'squat-genesis-b')`); err != nil {
		t.Fatalf("vmA exec 1: %v", err)
	}
	if _, err := vmA.Save(ctx, "genesis:particle-b"); err != nil {
		t.Fatalf("vmA save with op_id=genesis:particle-b: %v", err)
	}
	if _, err := vmA.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'shared-op-a')`); err != nil {
		t.Fatalf("vmA exec 2: %v", err)
	}
	rA, err := vmA.Save(ctx, "op-shared")
	if err != nil {
		t.Fatalf("vmA save with op-shared: %v", err)
	}

	// Initialize particle-b in the same ManifestService despite particle-a using "genesis:particle-b".
	genesisB, dekB, err := BootstrapGenesisSQLite(ctx, "particle-b", h.keys, func(db *sql.DB) error {
		_, err := db.Exec(`CREATE TABLE reports (id TEXT PRIMARY KEY, title TEXT NOT NULL); INSERT INTO reports (id, title) VALUES ('r0', 'genesis-b');`)
		return err
	}, 0)
	if err != nil {
		t.Fatalf("bootstrap particle-b: %v", err)
	}
	storedGenesisB, err := h.store.PutObject(genesisB)
	if err != nil {
		t.Fatalf("put particle-b genesis: %v", err)
	}
	if _, err := h.manifest.InitParticle(ctx, "particle-b", "vm-b1", storedGenesisB); err != nil {
		t.Fatalf("InitParticle(particle-b) must not be blocked by particle-a squatting op_id: %v", err)
	}

	vmB, err := OpenEncryptedSQLiteVM(ctx, VMConfig{
		ParticleID: "particle-b",
		VMID:       "vm-b1",
		Epoch:      1,
		Store:      h.store,
		Manifest:   h.manifest,
		Keys:       h.keys,
	}, storedGenesisB, dekB)
	if err != nil {
		t.Fatalf("open vmB: %v", err)
	}
	t.Cleanup(func() { _ = vmB.Close() })

	if _, err := vmB.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'shared-op-b')`); err != nil {
		t.Fatalf("vmB exec: %v", err)
	}
	rB, err := vmB.Save(ctx, "op-shared")
	if err != nil {
		t.Fatalf("vmB save with op-shared must not collide with particle-a: %v", err)
	}
	if rB.ParticleID != "particle-b" || rB.Seq != 1 || rB.AlreadyCommitted {
		t.Fatalf("unexpected particle-b receipt: %+v", rB)
	}

	// Independent idempotent replays of "op-shared" return each particle's own receipt.
	replayA, err := h.manifest.CommitWrite(ctx, CommitRequest{
		ParticleID:   "particle-a",
		VMID:         "vm-1",
		Epoch:        1,
		ParentSeq:    1,
		ParentDigest: rA.ParentDigest,
		NewSeq:       2,
		NewDigest:    rA.Digest,
		VersionID:    rA.VersionID,
		KeyID:        rA.KeyID,
		OpID:         "op-shared",
	})
	if err != nil || !replayA.AlreadyCommitted || replayA.ParticleID != "particle-a" || replayA.Digest != rA.Digest {
		t.Fatalf("replay particle-a op-shared: receipt=%+v err=%v", replayA, err)
	}
	replayB, err := h.manifest.CommitWrite(ctx, CommitRequest{
		ParticleID:   "particle-b",
		VMID:         "vm-b1",
		Epoch:        1,
		ParentSeq:    0,
		ParentDigest: storedGenesisB.Digest,
		NewSeq:       1,
		NewDigest:    rB.Digest,
		VersionID:    rB.VersionID,
		KeyID:        rB.KeyID,
		OpID:         "op-shared",
	})
	if err != nil || !replayB.AlreadyCommitted || replayB.ParticleID != "particle-b" || replayB.Digest != rB.Digest {
		t.Fatalf("replay particle-b op-shared: receipt=%+v err=%v", replayB, err)
	}
}

// TestImmutableStoreDefaultRetentionFloor verifies a caller-supplied RetentionUntil
// in the past (or shorter than defaultRetention) cannot weaken the store's default
// retention, while a longer caller-supplied RetentionUntil is preserved.
func TestImmutableStoreDefaultRetentionFloor(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	delRole, err := NewDeleteRole()
	if err != nil {
		t.Fatalf("new delete role: %v", err)
	}
	defaultRet := 24 * time.Hour
	store := NewImmutableStore(
		WithStoreClock(clock),
		WithDeleteRole(delRole),
		WithDefaultRetention(defaultRet),
	)

	// Past caller RetentionUntil must be raised to now + defaultRetention.
	pastRec, err := store.PutObject(BlobRecord{
		ParticleID:     "p-ret",
		VersionID:      "v-past",
		Seq:            0,
		KeyID:          "k-past",
		Ciphertext:     []byte("ciphertext-past-retention"),
		CreatedAt:      now.Add(-48 * time.Hour),
		RetentionUntil: now.Add(-24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("PutObject(past retention): %v", err)
	}
	wantMin := now.Add(defaultRet)
	if !pastRec.RetentionUntil.Equal(wantMin) {
		t.Fatalf("past RetentionUntil = %v, want %v", pastRec.RetentionUntil, wantMin)
	}
	delAuth := delRole.IssueDeleteAuthority("admin", "p-ret", "v-past", "early delete attempt", now.Add(48*time.Hour))
	if err := store.DeleteObject("p-ret", "v-past", delAuth); !errors.Is(err, ErrRetentionActive) {
		t.Fatalf("DeleteObject with past caller RetentionUntil: got %v, want ErrRetentionActive", err)
	}

	// Shorter-than-default RetentionUntil is also raised to now + defaultRetention.
	shortRec, err := store.PutObject(BlobRecord{
		ParticleID:     "p-ret",
		VersionID:      "v-short",
		Seq:            0,
		KeyID:          "k-short",
		Ciphertext:     []byte("ciphertext-short-retention"),
		RetentionUntil: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("PutObject(short retention): %v", err)
	}
	if !shortRec.RetentionUntil.Equal(wantMin) {
		t.Fatalf("short RetentionUntil = %v, want %v", shortRec.RetentionUntil, wantMin)
	}

	// Longer-than-default RetentionUntil is preserved.
	longerUntil := now.Add(72 * time.Hour)
	longRec, err := store.PutObject(BlobRecord{
		ParticleID:     "p-ret",
		VersionID:      "v-long",
		Seq:            0,
		KeyID:          "k-long",
		Ciphertext:     []byte("ciphertext-long-retention"),
		RetentionUntil: longerUntil,
	})
	if err != nil {
		t.Fatalf("PutObject(long retention): %v", err)
	}
	if !longRec.RetentionUntil.Equal(longerUntil) {
		t.Fatalf("long RetentionUntil = %v, want %v", longRec.RetentionUntil, longerUntil)
	}
}

// TestLostReplyPreservesPendingAcrossBlockedExecAndRecovers verifies that when
// Save loses its commit reply after the manifest durably committed, subsequent
// Exec calls and Save calls under a different opID fail with
// ErrPendingCommitUncertain without mutating SQLite or clearing the pending
// commit, allowing the caller to retry the original opID and resume saving.
func TestLostReplyPreservesPendingAcrossBlockedExecAndRecovers(t *testing.T) {
	ctx := t.Context()
	h := newTestHarness(t, "particle-lost-reply-guard", 24*time.Hour)

	errReplyLost := errors.New("simulated network error: reply lost")
	var dropOp2Once atomic.Bool
	dropOp2Once.Store(true)
	var serverOp2Receipt CommitReceipt

	flakyCommit := func(ctx context.Context, req CommitRequest) (CommitReceipt, error) {
		receipt, err := h.manifest.CommitWrite(ctx, req)
		if err != nil {
			return CommitReceipt{}, err
		}
		if req.OpID == "op-2" && dropOp2Once.CompareAndSwap(true, false) {
			serverOp2Receipt = receipt
			return CommitReceipt{}, errReplyLost
		}
		return receipt, nil
	}

	vm := h.openVM("vm-1", 1, h.genesisBlob, flakyCommit)

	// 1. Commit rev 1 (op-1) cleanly.
	if _, err := vm.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'rev-1')`); err != nil {
		t.Fatalf("exec rev 1: %v", err)
	}
	r1, err := vm.Save(ctx, "op-1")
	if err != nil {
		t.Fatalf("save op-1: %v", err)
	}
	if r1.Seq != 1 || r1.AlreadyCommitted {
		t.Fatalf("unexpected r1 receipt: %+v", r1)
	}

	// 2. Mutate via Exec, then Save("op-2") where CommitWrite commits on the
	// manifest but the reply is lost.
	if _, err := vm.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r2', 'rev-2')`); err != nil {
		t.Fatalf("exec rev 2: %v", err)
	}
	if _, err := vm.Save(ctx, "op-2"); !errors.Is(err, errReplyLost) {
		t.Fatalf("save op-2: got %v, want %v", err, errReplyLost)
	}
	if _, baseSeq, _, _ := vm.Head(); baseSeq != 1 {
		t.Fatalf("expected VM local head to remain at seq=1 after lost reply, got %d", baseSeq)
	}

	// 3. Exec while pending commit is uncertain MUST fail with ErrPendingCommitUncertain
	// without mutating local SQLite or clearing the pending commit.
	if _, err := vm.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r_blocked', 'must-not-insert')`); !errors.Is(err, ErrPendingCommitUncertain) {
		t.Fatalf("exec during uncertain pending commit: got %v, want ErrPendingCommitUncertain", err)
	}
	if got := h.reportTitles(vm); !reflect.DeepEqual(got, []string{"genesis-report", "rev-1", "rev-2"}) {
		t.Fatalf("blocked exec mutated local SQLite: got %v, want [genesis-report rev-1 rev-2]", got)
	}

	// 4. Save under a different opID MUST fail with ErrPendingCommitUncertain
	// without clearing the pending commit.
	if _, err := vm.Save(ctx, "op-3"); !errors.Is(err, ErrPendingCommitUncertain) {
		t.Fatalf("save op-3 during uncertain pending commit: got %v, want ErrPendingCommitUncertain", err)
	}

	// 5. Retry Save("op-2") -> MUST succeed with AlreadyCommitted=true, Seq=2,
	// advancing VM head.
	r2, err := vm.Save(ctx, "op-2")
	if err != nil {
		t.Fatalf("retry save op-2: %v", err)
	}
	if !r2.AlreadyCommitted || r2.Seq != 2 {
		t.Fatalf("unexpected retry receipt r2: %+v", r2)
	}
	wantR2 := serverOp2Receipt
	wantR2.AlreadyCommitted = true
	if r2 != wantR2 {
		t.Fatalf("retry receipt mismatch:\n got: %+v\nwant: %+v", r2, wantR2)
	}
	if _, baseSeq, baseDigest, baseVer := vm.Head(); baseSeq != 2 || baseDigest != r2.Digest || baseVer != r2.VersionID {
		t.Fatalf("VM head did not advance after op-2 recovery: seq=%d digest=%s ver=%s", baseSeq, baseDigest, baseVer)
	}

	// 6. Now Exec (new row) and Save("op-3") -> MUST succeed cleanly with Seq=3.
	if _, err := vm.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r3', 'rev-3')`); err != nil {
		t.Fatalf("exec rev 3 after recovery: %v", err)
	}
	r3, err := vm.Save(ctx, "op-3")
	if err != nil {
		t.Fatalf("save op-3 after recovery: %v", err)
	}
	if r3.Seq != 3 || r3.AlreadyCommitted || r3.ParentDigest != r2.Digest {
		t.Fatalf("unexpected r3 receipt: %+v", r3)
	}
	if err := vm.VerifyIntegrity(ctx); err != nil {
		t.Fatalf("vm integrity check after op-3: %v", err)
	}

	// Verify durable blob for seq=3 decrypts cleanly and contains exact committed rows.
	blob3, err := h.store.GetObject(h.particleID, r3.VersionID)
	if err != nil {
		t.Fatalf("get seq=3 blob: %v", err)
	}
	reader := h.openVM("vm-reader", 0, blob3, nil)
	if got := h.reportTitles(reader); !reflect.DeepEqual(got, []string{"genesis-report", "rev-1", "rev-2", "rev-3"}) {
		t.Fatalf("final durable rows = %v, want [genesis-report rev-1 rev-2 rev-3]", got)
	}
}

// TestOpenAndReloadRejectStaleSnapshotsAgainstManifestHead verifies that both
// OpenEncryptedSQLiteVM and ReloadFromBlob enforce manifest head matching at
// the load boundary, preventing stale reads or backward reloads.
func TestOpenAndReloadRejectStaleSnapshotsAgainstManifestHead(t *testing.T) {
	ctx := context.Background()
	h := newTestHarness(t, "particle-stale-open", 0)

	vm1 := h.openVM("vm-1", 1, h.genesisBlob, nil)
	if _, err := vm1.Exec(ctx, `INSERT INTO reports(id, title) VALUES ('r1', 'rev-1')`); err != nil {
		t.Fatalf("exec rev 1: %v", err)
	}
	r1, err := vm1.Save(ctx, "op-stale-check-1")
	if err != nil {
		t.Fatalf("save rev 1: %v", err)
	}
	if r1.Seq != 1 {
		t.Fatalf("seq = %d, want 1", r1.Seq)
	}

	// Attempting to open a VM directly on the retained genesis blob after rev 1 committed MUST fail.
	if _, err := OpenEncryptedSQLiteVM(ctx, VMConfig{
		ParticleID: h.particleID,
		VMID:       "v-stale",
		Epoch:      1,
		Store:      h.store,
		Manifest:   h.manifest,
		Keys:       h.keys,
	}, h.genesisBlob, h.genesisDEK); !errors.Is(err, ErrRollbackDetected) {
		t.Fatalf("OpenEncryptedSQLiteVM on stale genesis blob: got %v, want ErrRollbackDetected", err)
	}

	// Attempting to reload an active VM backward onto genesis blob MUST also fail.
	if err := vm1.ReloadFromBlob(ctx, h.genesisBlob, h.genesisDEK); !errors.Is(err, ErrRollbackDetected) {
		t.Fatalf("ReloadFromBlob backward to genesis blob: got %v, want ErrRollbackDetected", err)
	}
}
