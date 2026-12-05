package validationrun

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func setupIndexedFingerprintVault(t *testing.T, files map[string]string) (string, obsidian.VaultDefinition, *semdb.Store, func() *semdb.Store) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, files))
	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(t)
	_, err := meta.EnsureIndexed(t.Context(), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	_, err = ontologytest.Publish(t.Context(), meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	return root, vaultDef, store, func() *semdb.Store { return store }
}

func TestComputeInputFingerprintReactsToEveryInputClass(t *testing.T) {
	ctx := t.Context()
	baseFiles := map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n",
		"notes/a.md":                       "# A\n\nBody.\n",
	}

	t.Run("build version", func(t *testing.T) {
		_, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, BuildVersion: "build-1"})
		require.NoError(t, err)
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, BuildVersion: "build-2"})
		require.NoError(t, err)
		require.NotEqual(t, fp1.BuildVersionDigest, fp2.BuildVersionDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
	})

	t.Run("effective checks and validation config", func(t *testing.T) {
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NoError(t, writeFixtureFiles(root, map[string]string{
			".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\nvalidation:\n  default:\n    add: [link-hygiene]\n  brokenLinks:\n    placeholders: strict\n",
		}))
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NotEqual(t, fp1.ConfigDigest, fp2.ConfigDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
		require.Contains(t, fp2.SelectedChecks, validate.CheckLinkHygiene)
	})

	t.Run("schema identity", func(t *testing.T) {
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NoError(t, writeFixtureFiles(root, map[string]string{
			".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String\n  summary: String }\n",
		}))
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NotEqual(t, fp1.SchemaDigest, fp2.SchemaDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
	})

	t.Run("note content state", func(t *testing.T) {
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NoError(t, writeFixtureFiles(root, map[string]string{
			"notes/a.md": "# A\n\nUpdated body.\n",
		}))
		_, err = testNoteMetadata(t).EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
		require.NoError(t, err)
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NotEqual(t, fp1.InputRevision, fp2.InputRevision)
		require.NotEqual(t, fp1.NoteStateDigest, fp2.NoteStateDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
	})

	t.Run("code index revision", func(t *testing.T) {
		_, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		_, err = store.DB().ExecContext(ctx, `
			INSERT INTO files(path, lang, hash, indexer_version, parse_status, mtime)
			VALUES ('pkg/a.go', 'go', 'abc123', 'v1', 'ok', 100)
		`)
		require.NoError(t, err)
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NotEqual(t, fp1.CodeIndexDigest, fp2.CodeIndexDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
	})

	t.Run("internal files validation reads", func(t *testing.T) {
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)

		// Editing .rhizome/ignore must change InternalFilesDigest.
		require.NoError(t, writeFixtureFiles(root, map[string]string{".rhizome/ignore": "scratch/\n"}))
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NotEqual(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)

		// Adding a query recipe under .rhizome/query-recipes must also change InternalFilesDigest.
		require.NoError(t, writeFixtureFiles(root, map[string]string{
			".rhizome/query-recipes/example.yaml": "apiVersion: rhizome.query-recipe.v1\nid: ex\n",
		}))
		fp3, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.NotEqual(t, fp2.InternalFilesDigest, fp3.InternalFilesDigest)
		require.NotEqual(t, fp2.Digest, fp3.Digest)
	})

	t.Run("unrelated files and mtime-only touches keep fingerprint unchanged", func(t *testing.T) {
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)

		require.NoError(t, writeFixtureFiles(root, map[string]string{
			"README.txt":            "unrelated file\n",
			".rhizome/runtime.json": `{"pid":123}`,
		}))
		notePath := filepath.Join(root, "notes", "a.md")
		future := time.Now().Add(5 * time.Second)
		require.NoError(t, os.Chtimes(notePath, future, future))

		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store})
		require.NoError(t, err)
		require.Equal(t, fp1, fp2)
	})
}

func TestComputeInputFingerprintMatchesAcrossDistinctRootsAndRuntimeModes(t *testing.T) {
	ctx := t.Context()
	files := map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n",
		"notes/a.md":                       "# A\n\nBody.\n",
	}
	rootA, defA, storeA, _ := setupIndexedFingerprintVault(t, files)
	_, defB, storeB, _ := setupIndexedFingerprintVault(t, files)

	// Runtime-populated (indexing path) vs store-only (RefreshCoordinator path) must agree.
	runtimeA, err := ontologytest.Publish(ctx, testNoteMetadata(t), defA, &obsidian.Note{}, storeA)
	require.NoError(t, err)
	fpWithRuntime, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: defA, Store: storeA, Runtime: runtimeA})
	require.NoError(t, err)
	fpStoreOnly, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: defA, Store: storeA})
	require.NoError(t, err)
	require.Equal(t, fpWithRuntime, fpStoreOnly, "indexing and live refresh must produce identical fingerprints")

	// Identical content in a different vault root must produce the same ConfigIdentity and SchemaIdentity.
	fpOtherRoot, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: defB, Store: storeB})
	require.NoError(t, err)
	require.Equal(t, fpStoreOnly.Digest, fpOtherRoot.Digest, "ConfigIdentity must not depend on absolute root %s", rootA)
	require.Equal(t, fpStoreOnly.SchemaIdentity, fpOtherRoot.SchemaIdentity)
	require.Equal(t, fpStoreOnly.SelectedChecks, fpOtherRoot.SelectedChecks)
}

func TestSnapshotReusableRules(t *testing.T) {
	fp := InputFingerprint{
		Digest:         "sha256:abc",
		SchemaIdentity: "schema-1",
		InputRevision:  "notes-1",
		SelectedChecks: []string{validate.CheckOntology, validate.CheckIdentifiers, validate.CheckBrokenLinks},
	}
	base := semdb.ValidationStateSnapshot{
		HasSnapshot: true,
		State: semdb.ValidationState{
			Status:              semdb.ValidationStatusOK,
			Generation:          3,
			PublishedGeneration: 3,
		},
		Snapshot: semdb.ValidationSnapshot{
			Generation:     3,
			Completion:     semdb.ValidationCompletionComplete,
			SchemaIdentity: "schema-1",
			ConfigIdentity: "sha256:abc",
			InputRevision:  "notes-1",
			SelectedChecks: []string{validate.CheckOntology, validate.CheckIdentifiers, validate.CheckBrokenLinks},
			IssueCount:     2, // findings do not prevent reuse
			Checks: []semdb.ValidationCheckSnapshot{
				{Check: validate.CheckOntology, Outcome: semdb.ValidationCheckOutcomeNotApplicable},
				{Check: validate.CheckIdentifiers, Outcome: semdb.ValidationCheckOutcomeNotApplicable},
				{Check: validate.CheckBrokenLinks, Outcome: semdb.ValidationCheckOutcomeCompleted, IssueCount: 2},
			},
		},
	}
	require.True(t, SnapshotReusable(base, fp))

	for _, tc := range []struct {
		name   string
		mutate func(*semdb.ValidationStateSnapshot)
	}{
		{"missing snapshot", func(s *semdb.ValidationStateSnapshot) { s.HasSnapshot = false }},
		{"running status", func(s *semdb.ValidationStateSnapshot) { s.State.Status = semdb.ValidationStatusRunning }},
		{"error status", func(s *semdb.ValidationStateSnapshot) { s.State.Status = semdb.ValidationStatusError }},
		{"generation ahead", func(s *semdb.ValidationStateSnapshot) { s.State.Generation = 4 }},
		{"incomplete", func(s *semdb.ValidationStateSnapshot) { s.Snapshot.Completion = semdb.ValidationCompletionIncomplete }},
		{"stale reason", func(s *semdb.ValidationStateSnapshot) { s.Snapshot.StaleReason = "validation inputs changed" }},
		{"error count", func(s *semdb.ValidationStateSnapshot) { s.Snapshot.ErrorCount = 1 }},
		{"blocked check", func(s *semdb.ValidationStateSnapshot) {
			s.Snapshot.Checks[0].Outcome = semdb.ValidationCheckOutcomeBlocked
		}},
		{"config identity mismatch", func(s *semdb.ValidationStateSnapshot) { s.Snapshot.ConfigIdentity = "sha256:old" }},
		{"schema mismatch", func(s *semdb.ValidationStateSnapshot) { s.Snapshot.SchemaIdentity = "schema-old" }},
		{"input revision mismatch", func(s *semdb.ValidationStateSnapshot) { s.Snapshot.InputRevision = "notes-old" }},
		{"selected checks mismatch", func(s *semdb.ValidationStateSnapshot) {
			s.Snapshot.SelectedChecks = []string{validate.CheckBrokenLinks}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyState := base
			copyState.Snapshot.Checks = append([]semdb.ValidationCheckSnapshot(nil), base.Snapshot.Checks...)
			copyState.Snapshot.SelectedChecks = append([]string(nil), base.Snapshot.SelectedChecks...)
			tc.mutate(&copyState)
			require.False(t, SnapshotReusable(copyState, fp))
		})
	}
}

func TestVerifyCarriedPathsCurrent(t *testing.T) {
	ctx := context.Background()
	root, vaultDef, store, _ := setupIndexedFingerprintVault(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n",
		"notes/a.md":          "# A\n",
	})
	meta := testNoteMetadata(t)

	// Unrelated non-note path and unchanged persisted note stay current.
	require.NoError(t, writeFixtureFiles(root, map[string]string{"README.txt": "hello\n"}))
	ok, err := VerifyCarriedPathsCurrent(ctx, meta, vaultDef, store, []string{"README.txt", "notes/a.md"})
	require.NoError(t, err)
	require.True(t, ok)

	// Modifying a persisted note on disk without re-indexing returns false.
	require.NoError(t, writeFixtureFiles(root, map[string]string{"notes/a.md": "# A changed\n"}))
	ok, err = VerifyCarriedPathsCurrent(ctx, meta, vaultDef, store, []string{"notes/a.md"})
	require.NoError(t, err)
	require.False(t, ok)

	// Restore notes/a.md; creating a new note matching VaultDef returns false.
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		"notes/a.md": "# A\n",
		"notes/b.md": "# B\n",
	}))
	ok, err = VerifyCarriedPathsCurrent(ctx, meta, vaultDef, store, []string{"notes/b.md"})
	require.NoError(t, err)
	require.False(t, ok)
}
