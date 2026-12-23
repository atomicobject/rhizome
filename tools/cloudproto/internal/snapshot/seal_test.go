package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
)

var (
	v2SearchHandlePattern = regexp.MustCompile(`^n_[0-9a-f]{32}_[0-9a-f]{32}$`)
	v1SearchHandlePattern = regexp.MustCompile(`^n_[0-9a-f]{32}$`)
)

type projectionSpecNote struct {
	path string
	id   string
	body []byte
}

func setupRealProjection(t *testing.T, cliPath string, notes []projectionSpecNote, createEmptyNotesDir bool) (string, []ManifestEntry) {
	t.Helper()
	workDir := t.TempDir()
	vaultDir := filepath.Join(workDir, "proj")
	rhizomeDir := filepath.Join(vaultDir, ".rhizome")
	homeDir := filepath.Join(workDir, "home")
	xdgConfig := filepath.Join(workDir, "xdg", "config")
	xdgCache := filepath.Join(workDir, "xdg", "cache")
	xdgData := filepath.Join(workDir, "xdg", "data")
	xdgState := filepath.Join(workDir, "xdg", "state")
	tmpDir := filepath.Join(workDir, "tmp")

	for _, dir := range []string{vaultDir, rhizomeDir, homeDir, xdgConfig, xdgCache, xdgData, xdgState, tmpDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if createEmptyNotesDir || len(notes) > 0 {
		if err := os.MkdirAll(filepath.Join(vaultDir, "notes"), 0o700); err != nil {
			t.Fatalf("mkdir notes: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(rhizomeDir, "config.yml"), []byte(offlineVaultConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	manifest := make([]ManifestEntry, 0, len(notes))
	for _, n := range notes {
		full := filepath.Join(vaultDir, filepath.FromSlash(n.path))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatalf("mkdir note parent: %v", err)
		}
		if err := os.WriteFile(full, n.body, 0o600); err != nil {
			t.Fatalf("write note %s: %v", n.path, err)
		}
		sum := sha256.Sum256(n.body)
		manifest = append(manifest, ManifestEntry{
			Path:   n.path,
			SHA256: hex.EncodeToString(sum[:]),
			ID:     n.id,
		})
	}

	runRzmIndex(t, cliPath, workDir, vaultDir, "--rebuild")
	return vaultDir, manifest
}

func runRzmIndex(t *testing.T, cliPath, workDir, vaultDir string, extraArgs ...string) {
	t.Helper()
	args := append([]string{"index"}, extraArgs...)
	cmd := exec.CommandContext(context.Background(), cliPath, args...)
	cmd.Dir = vaultDir
	cmd.Env = isolatedCLIEnv(
		filepath.Join(workDir, "home"),
		filepath.Join(workDir, "xdg", "config"),
		filepath.Join(workDir, "xdg", "cache"),
		filepath.Join(workDir, "xdg", "data"),
		filepath.Join(workDir, "xdg", "state"),
		filepath.Join(workDir, "tmp"),
	)
	detachCommandTerminal(cmd)
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("rzm %v failed: %v\n%s", args, err, stderr.String())
	}
}

func execOnLiveDB(t *testing.T, dbPath string, statements ...string) {
	t.Helper()
	dsn := sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ExistingWrite: true})
	db, err := sqliteutil.OpenDSN(dsn, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		t.Fatalf("open live db: %v", err)
	}
	defer func() { _ = db.Close() }()
	for _, stmt := range statements {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
}

func TestSealProjectionRealRzmNotesAndStableHandles(t *testing.T) {
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	ctx := context.Background()

	idArch := "0123456789abcdef0123456789abcdef"
	idPlain := "11111111111111112222222222222222"
	idEmpty := "33333333333333334444444444444444"
	idPunct := "55555555555555556666666666666666"
	idUnicode := "77777777777777778888888888888888"
	idCRLF := "9999999999999999aaaaaaaaaaaaaaaa"
	idDupA := "bbbbbbbbbbbbbbbbcccccccccccccccc"
	idDupB := "ddddddddddddddddeeeeeeeeeeeeeeee"

	notes := []projectionSpecNote{
		{
			path: "notes/architecture.md",
			id:   idArch,
			body: []byte("---\ntitle: Warm Readers\ntags:\n  - cloud\n---\n\n# Warm Readers\n\nPrebooted readers verify detached snapshots.\n\n## Details\n\nQuantumalbatross token appears only here.\n\n## Details\n\nDuplicate heading at another byte offset.\n"),
		},
		{
			path: "notes/sub/plain.md",
			id:   idPlain,
			body: []byte("Plain markdown without any heading containing xylophonewidget.\n"),
		},
		{
			path: "notes/empty.md",
			id:   idEmpty,
			body: []byte(""),
		},
		{
			path: "notes/punct.md",
			id:   idPunct,
			body: []byte("--- *** !!!\n"),
		},
		{
			path: "notes/unicode.md",
			id:   idUnicode,
			body: []byte("# 日本語の見出し\n\nこんにちは世界と東京タワー。\n"),
		},
		{
			path: "notes/crlf.md",
			id:   idCRLF,
			body: []byte("# Windows Note\r\n\r\nCrlfmarker stays byte exact.\r\n"),
		},
		{
			path: "notes/dup-a.md",
			id:   idDupA,
			body: []byte("# Shared\n\nIdenticalbodytoken shared across two notes.\n"),
		},
		{
			path: "notes/dup-b.md",
			id:   idDupB,
			body: []byte("# Shared\n\nIdenticalbodytoken shared across two notes.\n"),
		},
	}

	vaultDir, manifest := setupRealProjection(t, cliPath, notes, true)
	tmp := isolatedTempDir(t)
	rev1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	key, ct, err := SealProjection(ctx, vaultDir, "vault-real", rev1, manifest)
	if err != nil {
		t.Fatalf("SealProjection: %v", err)
	}
	assertDirEmpty(t, tmp)

	r1, timings, err := Open(ctx, "vault-real", rev1, key, ct)
	if err != nil {
		t.Fatalf("Open v2: %v", err)
	}
	defer func() { _ = r1.Close() }()
	if timings.Verify <= 0 || timings.Write <= 0 || timings.Open <= 0 {
		t.Fatalf("expected positive timings, got %+v", timings)
	}

	// Verify Search handle format and exact byte retrieval for current handles and s_<stable>.
	ids, err := r1.Search(ctx, "Quantumalbatross")
	if err != nil {
		t.Fatalf("Search Quantumalbatross: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("expected 1 hit for Quantumalbatross, got %v", ids)
	}
	handle1 := ids[0]
	if !v2SearchHandlePattern.MatchString(handle1) {
		t.Fatalf("handle %q does not match n_<32lowerhex>_<32lowerhex>", handle1)
	}
	if !strings.HasSuffix(handle1, "_"+idArch) {
		t.Fatalf("handle %q missing expected stable suffix %q", handle1, idArch)
	}

	gotBody, err := r1.Note(handle1)
	if err != nil || !bytes.Equal(gotBody, notes[0].body) {
		t.Fatalf("Note(handle1) mismatch: err=%v len=%d", err, len(gotBody))
	}
	gotBody[0] ^= 0xff
	gotAgain, err := r1.Note("s_" + idArch)
	if err != nil || !bytes.Equal(gotAgain, notes[0].body) {
		t.Fatalf("Note(s_idArch) mismatch or mutated: err=%v", err)
	}

	// Empty 0-byte note and CRLF note must return exact bytes.
	gotEmpty, err := r1.Note("s_" + idEmpty)
	if err != nil || len(gotEmpty) != 0 {
		t.Fatalf("Note(s_idEmpty) failed: err=%v len=%d", err, len(gotEmpty))
	}
	gotCRLF, err := r1.Note("s_" + idCRLF)
	if err != nil || !bytes.Equal(gotCRLF, notes[5].body) {
		t.Fatalf("Note(s_idCRLF) mismatch: err=%v", err)
	}

	// Second Open of the exact same snapshot must mint distinct per-open prefix,
	// keep the same stable manifest ID suffix, accept s_<stable>, and NEVER accept handle1.
	r2, _, err := Open(ctx, "vault-real", rev1, key, ct)
	if err != nil {
		t.Fatalf("second Open v2: %v", err)
	}
	defer func() { _ = r2.Close() }()

	ids2, err := r2.Search(ctx, "Quantumalbatross")
	if err != nil || len(ids2) != 1 {
		t.Fatalf("second Search failed: err=%v ids=%v", err, ids2)
	}
	handle2 := ids2[0]
	if !v2SearchHandlePattern.MatchString(handle2) {
		t.Fatalf("handle2 %q invalid format", handle2)
	}
	if handle2 == handle1 {
		t.Fatalf("expected distinct per-open handle across Open calls, both %q", handle1)
	}
	if !strings.HasSuffix(handle2, "_"+idArch) {
		t.Fatalf("handle2 %q missing stable suffix %q", handle2, idArch)
	}
	if _, err := r2.Note(handle1); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("expected ErrNoteNotFound for prior n_ handle %q, got %v", handle1, err)
	}
	if body, err := r2.Note(handle2); err != nil || !bytes.Equal(body, notes[0].body) {
		t.Fatalf("r2.Note(handle2) mismatch: err=%v", err)
	}
	if body, err := r2.Note("s_" + idArch); err != nil || !bytes.Equal(body, notes[0].body) {
		t.Fatalf("r2.Note(s_idArch) mismatch: err=%v", err)
	}

	// Reject malformed/forged handles.
	for _, bad := range []string{
		"s_" + strings.ToUpper(idArch),
		"n_" + idArch,
		"n_" + strings.Repeat("0", 32) + "_" + idArch,
		"s_" + strings.Repeat("f", 32),
		"notes/architecture.md",
	} {
		if _, err := r2.Note(bad); !errors.Is(err, ErrNoteNotFound) {
			t.Fatalf("Note(%q): expected ErrNoteNotFound, got %v", bad, err)
		}
	}

	// Verify legacy v1 still returns n_<32lowerhex> and does not accept s_<...>.
	legacyKey, legacyCT, err := Build(ctx, cliPath, "legacy", "r1", 2)
	if err != nil {
		t.Fatalf("legacy Build: %v", err)
	}
	legacyReader, _, err := Open(ctx, "legacy", "r1", legacyKey, legacyCT)
	if err != nil {
		t.Fatalf("legacy Open: %v", err)
	}
	defer func() { _ = legacyReader.Close() }()
	q0, _ := Fixture("legacy", "r1", 0)
	legacyIDs, err := legacyReader.Search(ctx, q0)
	if err != nil || len(legacyIDs) != 1 || !v1SearchHandlePattern.MatchString(legacyIDs[0]) {
		t.Fatalf("unexpected legacy search handle: err=%v ids=%v", err, legacyIDs)
	}
	if _, err := legacyReader.Note("s_" + strings.TrimPrefix(legacyIDs[0], "n_")); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("legacy reader should reject s_ handle, got %v", err)
	}

	if err := legacyReader.Close(); err != nil {
		t.Fatalf("close legacy reader: %v", err)
	}
	if err := r2.Close(); err != nil {
		t.Fatalf("close r2: %v", err)
	}
	if err := r1.Close(); err != nil {
		t.Fatalf("close r1: %v", err)
	}
	assertDirEmpty(t, tmp)
}

func TestSealProjectionLiveWALBackupPreservesSourceAndSchemaProof(t *testing.T) {
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	ctx := context.Background()

	idA := "10000000000000000000000000000001"
	idB := "10000000000000000000000000000002"
	notes := []projectionSpecNote{
		{path: "notes/live-a.md", id: idA, body: []byte("# Live Alpha\n\nCommittedwalalpha stays searchable.\n")},
		{path: "notes/live-b.md", id: idB, body: []byte("# Live Beta\n\nCommittedwalbeta stays searchable.\n")},
	}
	vaultDir, manifest := setupRealProjection(t, cliPath, notes, true)
	tmp := isolatedTempDir(t)
	dbPath := filepath.Join(vaultDir, ".rhizome", "db.sqlite")

	// Simulate a running trusted rzm process holding WAL mode open with active
	// uncheckpointed WAL frames (disabling auto-checkpoint so -wal and -shm stay
	// populated and non-empty while SealProjection runs).
	liveDSN := sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ExistingWrite: true})
	liveDB, err := sqliteutil.OpenDSN(liveDSN, sqliteutil.Options{MaxOpenConns: 2, MaxIdleConns: 2})
	if err != nil {
		t.Fatalf("open live WAL db: %v", err)
	}
	defer func() { _ = liveDB.Close() }()

	if _, err := liveDB.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
		t.Fatalf("disable wal_autocheckpoint: %v", err)
	}
	// Hold a WAL reader open so SQLite keeps the WAL uncheckpointed, and write a
	// harmless index_metadata row into the WAL so db.sqlite-wal is non-empty!
	holderConn, err := liveDB.Conn(ctx)
	if err != nil {
		t.Fatalf("acquire holder conn: %v", err)
	}
	defer func() { _ = holderConn.Close() }()
	if _, err := holderConn.ExecContext(ctx, `BEGIN DEFERRED`); err != nil {
		t.Fatalf("holder begin: %v", err)
	}
	defer func() { _, _ = holderConn.ExecContext(context.Background(), `ROLLBACK`) }()
	var noteCount int
	if err := holderConn.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&noteCount); err != nil || noteCount != 2 {
		t.Fatalf("holder read failed: count=%d err=%v", noteCount, err)
	}

	// Commit a real write into the WAL (leaving it ONLY in db.sqlite-wal, NOT checkpointed).
	if _, err := liveDB.ExecContext(ctx, `INSERT OR REPLACE INTO index_metadata(key, value) VALUES ('live_wal_probe', 'active')`); err != nil {
		t.Fatalf("write live WAL frame: %v", err)
	}

	walInfo, err := os.Stat(dbPath + "-wal")
	if err != nil || walInfo.Size() == 0 {
		t.Fatalf("expected non-empty live -wal before backup, err=%v info=%v", err, walInfo)
	}
	if _, err := os.Stat(dbPath + "-shm"); err != nil {
		t.Fatalf("expected live -shm before backup, err=%v", err)
	}

	// Keep committing unrelated metadata writes into the live WAL concurrently
	// while SealProjection runs its online backup.
	writerDone := make(chan struct{})
	writerStop := make(chan struct{})
	go func() {
		defer close(writerDone)
		for i := 0; ; i++ {
			select {
			case <-writerStop:
				return
			default:
			}
			_, _ = liveDB.ExecContext(ctx, `INSERT OR REPLACE INTO index_metadata(key, value) VALUES ('live_wal_tick', ?)`, fmt.Sprintf("%d", i))
		}
	}()

	rev := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	key, ct, err := SealProjection(ctx, vaultDir, "vault-wal", rev, manifest)
	close(writerStop)
	<-writerDone
	if err != nil {
		t.Fatalf("SealProjection over live WAL: %v", err)
	}
	assertDirEmpty(t, tmp)

	// Confirm the live source DB is STILL in WAL mode with its WAL sidecar intact.
	var liveMode string
	if err := liveDB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&liveMode); err != nil {
		t.Fatalf("check live journal_mode: %v", err)
	}
	if !strings.EqualFold(liveMode, "wal") {
		t.Fatalf("live source DB journal_mode changed to %q", liveMode)
	}
	if info, err := os.Stat(dbPath + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("live -wal disappeared or emptied during backup: err=%v info=%v", err, info)
	}

	// Verify the sealed snapshot opens cleanly, contains the WAL-committed data,
	// and has a standalone DELETE-mode SQLite header with intact schema proof.
	r, _, err := Open(ctx, "vault-wal", rev, key, ct)
	if err != nil {
		t.Fatalf("Open live-WAL sealed snapshot: %v", err)
	}
	defer func() { _ = r.Close() }()

	var probeVal string
	if err := r.store.DB().QueryRowContext(ctx, `SELECT value FROM index_metadata WHERE key = 'live_wal_probe'`).Scan(&probeVal); err != nil || probeVal != "active" {
		t.Fatalf("expected WAL-committed frame in backed-up DB, got %q (err=%v)", probeVal, err)
	}
	ids, err := r.Search(ctx, "Committedwalalpha")
	if err != nil || len(ids) != 1 || !strings.HasSuffix(ids[0], "_"+idA) {
		t.Fatalf("search after live WAL backup failed: err=%v ids=%v", err, ids)
	}
	body, err := r.Note(ids[0])
	if err != nil || !bytes.Equal(body, notes[0].body) {
		t.Fatalf("note mismatch after live WAL backup: err=%v", err)
	}
}

func TestSealProjectionRenameDeletionAndVerifiedEmptyVault(t *testing.T) {
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	ctx := context.Background()

	// 1. Freshly indexed empty vault (notes/ absent and notes/ empty).
	for _, createNotesDir := range []bool{false, true} {
		t.Run(fmt.Sprintf("fresh-empty-dir=%v", createNotesDir), func(t *testing.T) {
			vaultDir, manifest := setupRealProjection(t, cliPath, nil, createNotesDir)
			tmp := isolatedTempDir(t)
			if len(manifest) != 0 {
				t.Fatalf("expected empty manifest")
			}
			key, ct, err := SealProjection(ctx, vaultDir, "vault-empty", "cccccccccccccccccccccccccccccccccccccccc", manifest)
			if err != nil {
				t.Fatalf("SealProjection empty vault: %v", err)
			}
			r, _, err := Open(ctx, "vault-empty", "cccccccccccccccccccccccccccccccccccccccc", key, ct)
			if err != nil {
				t.Fatalf("Open empty vault: %v", err)
			}
			ids, err := r.Search(ctx, "anything")
			if err != nil || len(ids) != 0 {
				t.Fatalf("expected 0 search hits on empty vault, got err=%v ids=%v", err, ids)
			}
			if _, err := r.Note("s_0123456789abcdef0123456789abcdef"); !errors.Is(err, ErrNoteNotFound) {
				t.Fatalf("expected ErrNoteNotFound on empty vault, got %v", err)
			}
			if err := r.Close(); err != nil {
				t.Fatalf("close empty vault reader: %v", err)
			}
			assertDirEmpty(t, tmp)
		})
	}

	// 2. Rename carrying stable ID across revisions, deletion of a note, then deletion of the last note.
	idKeep := "aaaaaaaaaaaaaaaa0000000000000001"
	idDrop := "aaaaaaaaaaaaaaaa0000000000000002"
	workDir := t.TempDir()
	vaultDir := filepath.Join(workDir, "proj")
	rhizomeDir := filepath.Join(vaultDir, ".rhizome")
	for _, dir := range []string{
		vaultDir, rhizomeDir, filepath.Join(vaultDir, "notes"),
		filepath.Join(workDir, "home"), filepath.Join(workDir, "xdg", "config"),
		filepath.Join(workDir, "xdg", "cache"), filepath.Join(workDir, "xdg", "data"),
		filepath.Join(workDir, "xdg", "state"), filepath.Join(workDir, "tmp"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(rhizomeDir, "config.yml"), []byte(offlineVaultConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	tmp := isolatedTempDir(t)

	bodyKeepV1 := []byte("# Original Title\n\nKeepv1token lives here.\n")
	bodyDropV1 := []byte("# Temporary\n\nDropv1token will be deleted.\n")
	if err := os.WriteFile(filepath.Join(vaultDir, "notes", "orig.md"), bodyKeepV1, 0o600); err != nil {
		t.Fatalf("write orig.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "notes", "drop.md"), bodyDropV1, 0o600); err != nil {
		t.Fatalf("write drop.md: %v", err)
	}
	runRzmIndex(t, cliPath, workDir, vaultDir, "--rebuild")

	sumKeepV1 := sha256.Sum256(bodyKeepV1)
	sumDropV1 := sha256.Sum256(bodyDropV1)
	manifest1 := []ManifestEntry{
		{Path: "notes/orig.md", SHA256: hex.EncodeToString(sumKeepV1[:]), ID: idKeep},
		{Path: "notes/drop.md", SHA256: hex.EncodeToString(sumDropV1[:]), ID: idDrop},
	}
	k1, ct1, err := SealProjection(ctx, vaultDir, "vault-evolve", "rev1", manifest1)
	if err != nil {
		t.Fatalf("SealProjection rev1: %v", err)
	}
	r1, _, err := Open(ctx, "vault-evolve", "rev1", k1, ct1)
	if err != nil {
		t.Fatalf("Open rev1: %v", err)
	}
	rev1IDs, err := r1.Search(ctx, "Keepv1token")
	if err != nil || len(rev1IDs) != 1 {
		t.Fatalf("rev1 search failed: err=%v ids=%v", err, rev1IDs)
	}
	rev1Handle := rev1IDs[0]
	_ = r1.Close()

	// Rename orig.md -> moved.md (carrying idKeep), edit body, delete drop.md.
	if err := os.Remove(filepath.Join(vaultDir, "notes", "orig.md")); err != nil {
		t.Fatalf("remove orig.md: %v", err)
	}
	if err := os.Remove(filepath.Join(vaultDir, "notes", "drop.md")); err != nil {
		t.Fatalf("remove drop.md: %v", err)
	}
	bodyKeepV2 := []byte("# Renamed Title\n\nKeepv2token lives at moved path.\n")
	if err := os.WriteFile(filepath.Join(vaultDir, "notes", "moved.md"), bodyKeepV2, 0o600); err != nil {
		t.Fatalf("write moved.md: %v", err)
	}

	// Before re-indexing, sealing rev2 against stale DB MUST fail!
	sumKeepV2 := sha256.Sum256(bodyKeepV2)
	manifest2 := []ManifestEntry{
		{Path: "notes/moved.md", SHA256: hex.EncodeToString(sumKeepV2[:]), ID: idKeep},
	}
	if _, _, err := SealProjection(ctx, vaultDir, "vault-evolve", "rev2", manifest2); !errors.Is(err, ErrDatabaseMismatch) {
		t.Fatalf("expected ErrDatabaseMismatch before reindex, got %v", err)
	}

	// Incremental real rzm index (not --rebuild) reconciles rename & deletion.
	runRzmIndex(t, cliPath, workDir, vaultDir)

	k2, ct2, err := SealProjection(ctx, vaultDir, "vault-evolve", "rev2", manifest2)
	if err != nil {
		t.Fatalf("SealProjection rev2: %v", err)
	}
	r2, _, err := Open(ctx, "vault-evolve", "rev2", k2, ct2)
	if err != nil {
		t.Fatalf("Open rev2: %v", err)
	}
	// Prior revision n_ handle MUST be rejected!
	if _, err := r2.Note(rev1Handle); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("expected ErrNoteNotFound for rev1 n_ handle on rev2, got %v", err)
	}
	// Stable s_ handle resolves the renamed note's new body!
	resolved, err := r2.Note("s_" + idKeep)
	if err != nil || !bytes.Equal(resolved, bodyKeepV2) {
		t.Fatalf("stable re-resolution failed across rename: err=%v", err)
	}
	// Deleted note's stable handle returns ErrNoteNotFound and deleted token returns 0 hits!
	if _, err := r2.Note("s_" + idDrop); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("expected ErrNoteNotFound for deleted note stable id, got %v", err)
	}
	if hits, err := r2.Search(ctx, "Dropv1token"); err != nil || len(hits) != 0 {
		t.Fatalf("expected 0 hits for deleted note token, got err=%v hits=%v", err, hits)
	}
	_ = r2.Close()

	// Delete the last remaining note and incrementally reindex -> verified empty vault!
	if err := os.Remove(filepath.Join(vaultDir, "notes", "moved.md")); err != nil {
		t.Fatalf("remove moved.md: %v", err)
	}
	runRzmIndex(t, cliPath, workDir, vaultDir)

	k3, ct3, err := SealProjection(ctx, vaultDir, "vault-evolve", "rev3", []ManifestEntry{})
	if err != nil {
		t.Fatalf("SealProjection rev3 empty after last delete: %v", err)
	}
	r3, _, err := Open(ctx, "vault-evolve", "rev3", k3, ct3)
	if err != nil {
		t.Fatalf("Open rev3 empty after last delete: %v", err)
	}
	if hits, err := r3.Search(ctx, "Keepv2token"); err != nil || len(hits) != 0 {
		t.Fatalf("expected 0 hits on emptied vault, got err=%v hits=%v", err, hits)
	}
	if _, err := r3.Note("s_" + idKeep); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("expected ErrNoteNotFound for last deleted note, got %v", err)
	}
	if err := r3.Close(); err != nil {
		t.Fatalf("close r3: %v", err)
	}
	assertDirEmpty(t, tmp)
}

func cloneProjectionDir(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "proj")
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatalf("clone projection dir: %v", err)
	}
	return dst
}

func TestSealAndOpenV2RejectTamperedMissingFTSAndStaleDB(t *testing.T) {
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	ctx := context.Background()

	id1 := "20000000000000000000000000000001"
	id2 := "20000000000000000000000000000002"
	baseNotes := []projectionSpecNote{
		{
			path: "notes/one.md",
			id:   id1,
			body: []byte("# First\n\nFirstsectionalpha text.\n\n## Second\n\nSecondsectionbeta text.\n"),
		},
		{
			path: "notes/two.md",
			id:   id2,
			body: []byte("# Another\n\nAnothernotegamma text.\n"),
		},
	}

	// Build a clean baseline projection and get its standalone DB bytes + sourceNotes for Open tests.
	baseDir, baseManifest := setupRealProjection(t, cliPath, baseNotes, true)
	baseKey, baseCT, err := SealProjection(ctx, baseDir, "vault-tamper", "r1", baseManifest)
	if err != nil {
		t.Fatalf("baseline SealProjection: %v", err)
	}
	pt, err := decryptCiphertext("vault-tamper", "r1", baseKey, baseCT)
	if err != nil {
		t.Fatalf("decrypt baseline: %v", err)
	}
	dec, err := decodePayload("vault-tamper", "r1", pt)
	if err != nil {
		t.Fatalf("decode baseline: %v", err)
	}
	cleanDB := bytes.Clone(dec.dbBytes)
	cleanNotes := make([]sourceNote, len(dec.notes))
	for i, n := range dec.notes {
		cleanNotes[i] = sourceNote{
			path:     n.path,
			body:     bytes.Clone(n.body),
			sha256:   n.sha256,
			stableID: n.stableID,
		}
	}

	corruptDB := bytes.Clone(cleanDB)
	for off := 4096; off < len(corruptDB) && off < 4096*16; off += 4096 {
		for j := 0; j < 64 && off+j < len(corruptDB); j++ {
			corruptDB[off+j] ^= 0xaa
		}
	}

	// Test every tamper/stale/missing-FTS condition at BOTH SealProjection (live DB) and Open (sealed v2 payload).
	dbTamperCases := []struct {
		name           string
		stmts          []string
		wantFutureType bool
	}{
		{
			name:  "empty intel_fts",
			stmts: []string{`DELETE FROM intel_fts`},
		},
		{
			name:  "missing FTS for one note",
			stmts: []string{`DELETE FROM intel_fts WHERE path = 'notes/two.md'`},
		},
		{
			name:  "missing single doc_section in FTS",
			stmts: []string{`DELETE FROM intel_fts WHERE rowid = (SELECT MIN(rowid) FROM intel_fts WHERE item_type = 'doc_section')`},
		},
		{
			name:  "missing intel_fts_rowid mapping",
			stmts: []string{`DELETE FROM intel_fts_rowid WHERE item_type = 'doc_section'`},
		},
		{
			name: "tampered FTS body text",
			stmts: []string{
				`DELETE FROM intel_fts WHERE path = 'notes/two.md'`,
				`INSERT INTO intel_fts(rowid, item_type, item_id, path, title, body) SELECT r.fts_rowid, 'doc_section', s.section_id, s.path, s.title, 'TAMPERED STALE BODY' FROM intel_doc_sections s JOIN intel_fts_rowid r ON r.item_type = 'doc_section' AND r.item_id = s.section_id WHERE s.path = 'notes/two.md'`,
			},
		},
		{
			name:  "deleted section from intel_doc_sections and intel_fts",
			stmts: []string{`DELETE FROM intel_fts WHERE item_id IN (SELECT section_id FROM intel_doc_sections WHERE path = 'notes/one.md' AND title = 'Second')`, `DELETE FROM intel_fts_rowid WHERE item_id IN (SELECT section_id FROM intel_doc_sections WHERE path = 'notes/one.md' AND title = 'Second')`, `DELETE FROM intel_doc_sections WHERE path = 'notes/one.md' AND title = 'Second'`},
		},
		{
			name:  "tampered intel_doc_sections content",
			stmts: []string{`UPDATE intel_doc_sections SET content = 'altered' WHERE path = 'notes/two.md'`},
		},
		{
			name:  "stale deleted-note ontology_record in intel_fts",
			stmts: []string{`INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES ('ontology_record', 'ghost-1', 'notes/deleted.md', 'Ghost', 'stale ghost text')`},
		},
		{
			name:  "stale deleted-note ontology_note_intro in intel_fts",
			stmts: []string{`INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES ('ontology_note_intro', 'ghost-1', 'notes/deleted.md', 'Ghost', 'stale ghost text')`},
		},
		{
			name:  "extra unindexed row in notes table",
			stmts: []string{`INSERT INTO notes(path, title, content_hash, indexer_version, mtime, size, indexed_at) VALUES ('notes/zombie.md', 'Zombie', '', '', 0, 0, 0)`},
		},
		{
			name:  "stale projection status",
			stmts: []string{`UPDATE note_projection_state SET status = 'stale'`},
		},
		{
			name:  "unready metadata state",
			stmts: []string{`UPDATE note_metadata_state SET ready = 0`},
		},
		{
			name:  "missing schema validation proof",
			stmts: []string{`DELETE FROM rzm_migration_validation WHERE domain = 'intel'`},
		},
		{
			name:  "mismatched schema validation proof",
			stmts: []string{`UPDATE rzm_migration_validation SET sqlite_schema_version = -1 WHERE domain = 'intel'`},
		},
		{
			name:           "incompatible future schema",
			stmts:          []string{`UPDATE rzm_migration_state SET version = 999999 WHERE domain = 'intel'`},
			wantFutureType: true,
		},
	}

	for _, tc := range dbTamperCases {
		t.Run("seal/"+tc.name, func(t *testing.T) {
			projDir := cloneProjectionDir(t, baseDir)
			execOnLiveDB(t, filepath.Join(projDir, ".rhizome", "db.sqlite"), tc.stmts...)
			tmp := isolatedTempDir(t)
			_, _, err := SealProjection(ctx, projDir, "vault-tamper", "r1", baseManifest)
			if !errors.Is(err, ErrDatabaseMismatch) {
				t.Fatalf("SealProjection(%s): expected ErrDatabaseMismatch, got %v", tc.name, err)
			}
			if tc.wantFutureType {
				var futureErr *migration.ErrFutureSchema
				if !errors.As(err, &futureErr) {
					t.Fatalf("SealProjection(%s): expected ErrFutureSchema, got %v", tc.name, err)
				}
			}
			assertDirEmpty(t, tmp)
		})

		t.Run("open/"+tc.name, func(t *testing.T) {
			mutDB := mutateStandaloneDB(t, cleanDB, tc.stmts...)
			k, ct, err := sealPayloadV2("vault-tamper", "r1", mutDB, cleanNotes)
			if err != nil {
				t.Fatalf("sealPayloadV2: %v", err)
			}
			tmp := isolatedTempDir(t)
			r, _, err := Open(ctx, "vault-tamper", "r1", k, ct)
			if r != nil {
				_ = r.Close()
				t.Fatal("expected nil reader")
			}
			if !errors.Is(err, ErrDatabaseMismatch) {
				t.Fatalf("Open(%s): expected ErrDatabaseMismatch, got %v", tc.name, err)
			}
			assertNoSecretLeak(t, err, "notes/one.md", "notes/two.md", "Firstsectionalpha", "Anothernotegamma")
			if tc.wantFutureType {
				var futureErr *migration.ErrFutureSchema
				if !errors.As(err, &futureErr) {
					t.Fatalf("Open(%s): expected ErrFutureSchema, got %v", tc.name, err)
				}
			}
			assertDirEmpty(t, tmp)
		})
	}

	t.Run("open/corrupt interior pages", func(t *testing.T) {
		k, ct, err := sealPayloadV2("vault-tamper", "r1", corruptDB, cleanNotes)
		if err != nil {
			t.Fatalf("sealPayloadV2: %v", err)
		}
		tmp := isolatedTempDir(t)
		if r, _, err := Open(ctx, "vault-tamper", "r1", k, ct); r != nil || !errors.Is(err, ErrDatabaseMismatch) {
			if r != nil {
				_ = r.Close()
			}
			t.Fatalf("expected ErrDatabaseMismatch for corruptDB, got %v", err)
		}
		assertDirEmpty(t, tmp)
	})

	t.Run("seal/corrupt interior pages", func(t *testing.T) {
		projDir := cloneProjectionDir(t, baseDir)
		dbPath := filepath.Join(projDir, ".rhizome", "db.sqlite")
		if err := os.WriteFile(dbPath, corruptDB, 0o600); err != nil {
			t.Fatalf("overwrite db with corrupt bytes: %v", err)
		}
		tmp := isolatedTempDir(t)
		if _, _, err := SealProjection(ctx, projDir, "vault-tamper", "r1", baseManifest); !errors.Is(err, ErrDatabaseMismatch) {
			t.Fatalf("expected ErrDatabaseMismatch for corrupt live db, got %v", err)
		}
		assertDirEmpty(t, tmp)
	})
}

func TestSealProjectionRejectsBadInputsFilesSymlinksAndManifests(t *testing.T) {
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	ctx := context.Background()

	validSum := strings.Repeat("a", 64)
	validID := strings.Repeat("b", 32)
	validID2 := strings.Repeat("c", 32)

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"null", "null"},
		{"object", `{}`},
		{"unknown field", `[{"path":"notes/a.md","sha256":"` + validSum + `","id":"` + validID + `","extra":1}]`},
		{"trailing JSON", `[] []`},
		{"path missing notes prefix", `[{"path":"a.md","sha256":"` + validSum + `","id":"` + validID + `"}]`},
		{"traversal path", `[{"path":"notes/../escape.md","sha256":"` + validSum + `","id":"` + validID + `"}]`},
		{"non-md path", `[{"path":"notes/a.txt","sha256":"` + validSum + `","id":"` + validID + `"}]`},
		{"duplicate case-folded path", `[{"path":"notes/a.md","sha256":"` + validSum + `","id":"` + validID + `"},{"path":"notes/A.md","sha256":"` + validSum + `","id":"` + validID2 + `"}]`},
		{"uppercase sha256", `[{"path":"notes/a.md","sha256":"` + strings.Repeat("A", 64) + `","id":"` + validID + `"}]`},
		{"short sha256", `[{"path":"notes/a.md","sha256":"abcd","id":"` + validID + `"}]`},
		{"uppercase id", `[{"path":"notes/a.md","sha256":"` + validSum + `","id":"` + strings.Repeat("B", 32) + `"}]`},
		{"short id", `[{"path":"notes/a.md","sha256":"` + validSum + `","id":"abcd"}]`},
		{"duplicate id", `[{"path":"notes/a.md","sha256":"` + validSum + `","id":"` + validID + `"},{"path":"notes/b.md","sha256":"` + validSum + `","id":"` + validID + `"}]`},
	} {
		t.Run("manifest/"+tc.name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(tc.raw)); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("ParseManifest(%s): expected ErrInvalidInput, got %v", tc.name, err)
			}
		})
	}

	// Empty array is valid.
	if entries, err := ParseManifest([]byte("[]")); err != nil || len(entries) != 0 {
		t.Fatalf("ParseManifest([]): err=%v entries=%v", err, entries)
	}

	// Filesystem tampering / mismatch checks on a real projection.
	idA := "30000000000000000000000000000001"
	notes := []projectionSpecNote{
		{path: "notes/a.md", id: idA, body: []byte("# Alpha\n\nOriginal content.\n")},
	}

	t.Run("disk file sha mismatch", func(t *testing.T) {
		projDir, manifest := setupRealProjection(t, cliPath, notes, true)
		if err := os.WriteFile(filepath.Join(projDir, "notes", "a.md"), []byte("# Alpha\n\nTampered on disk.\n"), 0o600); err != nil {
			t.Fatalf("tamper note: %v", err)
		}
		tmp := isolatedTempDir(t)
		if _, _, err := SealProjection(ctx, projDir, "v", "r1", manifest); !errors.Is(err, ErrDatabaseMismatch) {
			t.Fatalf("expected ErrDatabaseMismatch on disk sha mismatch, got %v", err)
		}
		assertDirEmpty(t, tmp)
	})

	t.Run("extra unmanifested file in notes", func(t *testing.T) {
		projDir, manifest := setupRealProjection(t, cliPath, notes, true)
		if err := os.WriteFile(filepath.Join(projDir, "notes", "extra.md"), []byte("# Extra\n"), 0o600); err != nil {
			t.Fatalf("write extra note: %v", err)
		}
		tmp := isolatedTempDir(t)
		if _, _, err := SealProjection(ctx, projDir, "v", "r1", manifest); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for extra unmanifested file, got %v", err)
		}
		assertDirEmpty(t, tmp)
	})

	t.Run("missing file on disk", func(t *testing.T) {
		projDir, manifest := setupRealProjection(t, cliPath, notes, true)
		if err := os.Remove(filepath.Join(projDir, "notes", "a.md")); err != nil {
			t.Fatalf("remove note: %v", err)
		}
		tmp := isolatedTempDir(t)
		if _, _, err := SealProjection(ctx, projDir, "v", "r1", manifest); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for missing note, got %v", err)
		}
		assertDirEmpty(t, tmp)
	})

	if runtime.GOOS != "windows" {
		t.Run("symlink inside notes", func(t *testing.T) {
			projDir, manifest := setupRealProjection(t, cliPath, notes, true)
			target := filepath.Join(t.TempDir(), "outside.md")
			if err := os.WriteFile(target, []byte("# Outside\n"), 0o600); err != nil {
				t.Fatalf("write outside file: %v", err)
			}
			if err := os.Symlink(target, filepath.Join(projDir, "notes", "link.md")); err != nil {
				t.Fatalf("symlink: %v", err)
			}
			tmp := isolatedTempDir(t)
			if _, _, err := SealProjection(ctx, projDir, "v", "r1", manifest); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput for symlink in notes, got %v", err)
			}
			assertDirEmpty(t, tmp)
		})

		t.Run("symlink db.sqlite", func(t *testing.T) {
			projDir, manifest := setupRealProjection(t, cliPath, notes, true)
			dbPath := filepath.Join(projDir, ".rhizome", "db.sqlite")
			moved := filepath.Join(t.TempDir(), "real.sqlite")
			raw, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatalf("read db: %v", err)
			}
			if err := os.WriteFile(moved, raw, 0o600); err != nil {
				t.Fatalf("write moved db: %v", err)
			}
			if err := os.Remove(dbPath); err != nil {
				t.Fatalf("remove db: %v", err)
			}
			if err := os.Symlink(moved, dbPath); err != nil {
				t.Fatalf("symlink db: %v", err)
			}
			tmp := isolatedTempDir(t)
			if _, _, err := SealProjection(ctx, projDir, "v", "r1", manifest); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput for symlink db.sqlite, got %v", err)
			}
			assertDirEmpty(t, tmp)
		})
	}
}

func rawEncodePayloadV2(vault, rev string, dbBytes []byte, dbSum [32]byte, noteCount uint32, rawNotes []byte) []byte {
	out := make([]byte, 0, 128+len(dbBytes)+len(rawNotes))
	out = append(out, payloadMagic...)
	out = append(out, payloadVersionV2)
	out = binary.BigEndian.AppendUint32(out, uint32(len(vault)))
	out = append(out, vault...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(rev)))
	out = append(out, rev...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(dbBytes)))
	out = append(out, dbSum[:]...)
	out = append(out, dbBytes...)
	out = binary.BigEndian.AppendUint32(out, noteCount)
	out = append(out, rawNotes...)
	return out
}

func appendRawNoteV2(dst []byte, stableID [stableIDSize]byte, p string, body []byte, sum [32]byte) []byte {
	dst = append(dst, stableID[:]...)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(p)))
	dst = append(dst, p...)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(body)))
	dst = append(dst, sum[:]...)
	dst = append(dst, body...)
	return dst
}

func TestOpenRejectsMalformedV2Payloads(t *testing.T) {
	tmp := isolatedTempDir(t)
	ctx := context.Background()
	var key Key
	key[0] = 0x77

	validDB := makeMinimalStandaloneSQLiteHeader()
	validDBSum := sha256.Sum256(validDB)
	body := []byte("# Note\n\nhello\n")
	bodySum := sha256.Sum256(body)
	var id1, id2 [stableIDSize]byte
	id1[0] = 1
	id2[0] = 2

	oneNote := appendRawNoteV2(nil, id1, "notes/a.md", body, bodySum)
	dupIDNotes := appendRawNoteV2(bytes.Clone(oneNote), id1, "notes/b.md", body, bodySum)
	noPrefixNote := appendRawNoteV2(nil, id2, "outside.md", body, bodySum)

	cases := []struct {
		name      string
		plaintext []byte
	}{
		{"unsupported version 3", []byte(payloadMagic + "\x03")},
		{"duplicate stable id", rawEncodePayloadV2("alpha", "r1", validDB, validDBSum, 2, dupIDNotes)},
		{"path missing notes prefix", rawEncodePayloadV2("alpha", "r1", validDB, validDBSum, 1, noPrefixNote)},
		{"trailing bytes after empty v2", append(rawEncodePayloadV2("alpha", "r1", validDB, validDBSum, 0, nil), 0x01)},
		{"truncated v2 note record", rawEncodePayloadV2("alpha", "r1", validDB, validDBSum, 1, oneNote[:len(oneNote)-2])},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := encryptPlaintext("alpha", "r1", key, tc.plaintext)
			if err != nil {
				t.Fatalf("encryptPlaintext: %v", err)
			}
			r, _, err := Open(ctx, "alpha", "r1", key, ct)
			if r != nil {
				_ = r.Close()
				t.Fatal("expected nil reader")
			}
			if !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("expected ErrInvalidPayload, got %v", err)
			}
			assertDirEmpty(t, tmp)
		})
	}
}

func TestOpenDoesNotRejectReadOnlySourceDBForBackup(t *testing.T) {
	cliPath := resolveTestCLI(t)
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only test requires Unix")
	}
	poisonAmbientEnv(t)
	ctx := context.Background()

	idA := "40000000000000000000000000000001"
	notes := []projectionSpecNote{
		{path: "notes/ro.md", id: idA, body: []byte("# ReadOnly\n\nReadonlybackuptoken works.\n")},
	}
	projDir, manifest := setupRealProjection(t, cliPath, notes, true)
	dbPath := filepath.Join(projDir, ".rhizome", "db.sqlite")
	if err := checkpointStandaloneDB(ctx, dbPath); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if err := os.Chmod(dbPath, 0o400); err != nil {
		t.Fatalf("chmod ro: %v", err)
	}
	defer func() { _ = os.Chmod(dbPath, 0o600) }()
	tmp := isolatedTempDir(t)

	// Verify openSourceSQLiteForBackup falls back cleanly to mode=ro when db.sqlite is 0400.
	key, ct, err := SealProjection(ctx, projDir, "vault-ro", "r1", manifest)
	if err != nil {
		t.Fatalf("SealProjection on 0400 db.sqlite: %v", err)
	}
	r, _, err := Open(ctx, "vault-ro", "r1", key, ct)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ids, err := r.Search(ctx, "Readonlybackuptoken")
	if err != nil || len(ids) != 1 || !strings.HasSuffix(ids[0], "_"+idA) {
		t.Fatalf("search failed: err=%v ids=%v", err, ids)
	}
	_ = r.Close()
	assertDirEmpty(t, tmp)
}
