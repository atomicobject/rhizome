package validationrun

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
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

	t.Run("non-note attachments and ignored note content", func(t *testing.T) {
		files := map[string]string{
			".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
			".rhizome/ignore":     "ignored/\n",
			"notes/a.md":          "# A\n\nSee [[diagram.png]] and [[ref#Old]].\n",
			"ignored/ref.md":      "# Old\n",
		}
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, files)
		meta := testNoteMetadata(t)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)

		// Adding a non-note attachment changes InternalFilesDigest.
		require.NoError(t, writeFixtureFiles(root, map[string]string{"assets/diagram.png": "pngdata"}))
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)

		// Same-size edit to an ignored note changes InternalFilesDigest.
		require.NoError(t, writeFixtureFiles(root, map[string]string{"ignored/ref.md": "# New\n"}))
		fp3, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp2.InternalFilesDigest, fp3.InternalFilesDigest)
		require.NotEqual(t, fp2.Digest, fp3.Digest)
	})

	t.Run("starter template.yaml", func(t *testing.T) {
		files := map[string]string{
			".rhizome/config.yml":            "notes:\n  includes: ['**/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
			"starters/demo/agents/AGENTS.md": "See [[Recipient]].\n",
		}
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, files)
		meta := testNoteMetadata(t)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)

		require.NoError(t, writeFixtureFiles(root, map[string]string{"starters/demo/template.yaml": "id: demo\n"}))
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest)

		// Same-size content edit flips template digest.
		require.NoError(t, writeFixtureFiles(root, map[string]string{"starters/demo/template.yaml": "id: next\n"}))
		fp3, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp2.InternalFilesDigest, fp3.InternalFilesDigest)
	})

	t.Run("git evidence for nested repo, index, and shallow status", func(t *testing.T) {
		repoRoot := t.TempDir()
		runGit := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
				"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
			)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "git %v failed: %s", args, string(out))
		}
		runGit("init")
		vaultRoot := filepath.Join(repoRoot, "docs", "vault")
		require.NoError(t, writeFixtureFiles(vaultRoot, map[string]string{
			".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n",
			"notes/a.md":          "# A\n\nSee [[Missing]].\n",
		}))
		runGit("add", "docs/vault/notes/a.md", "docs/vault/.rhizome/config.yml")
		runGit("commit", "-m", "initial")

		store := openTestStore(t, vaultRoot)
		vaultDef := obsidian.VaultDefinition{Path: vaultRoot, Links: obsidian.LinkTypeBoth}
		meta := testNoteMetadata(t)
		_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
		require.NoError(t, err)

		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)

		// Staging a file changes .git/index without changing HEAD.
		require.NoError(t, writeFixtureFiles(repoRoot, map[string]string{"staged.txt": "hello\n"}))
		runGit("add", "staged.txt")
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)

		// Flipping shallow status via .git/shallow changes digest without changing HEAD.
		require.NoError(t, os.WriteFile(filepath.Join(repoRoot, ".git", "shallow"), []byte("0000000000000000000000000000000000000000\n"), 0o644))
		fp3, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp2.InternalFilesDigest, fp3.InternalFilesDigest)
		require.NotEqual(t, fp2.Digest, fp3.Digest)
	})

	t.Run("code.scan files when code indexing is disabled", func(t *testing.T) {
		files := map[string]string{
			".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md']\ncode:\n  enabled: false\n  scan: ['scripts/*.sh']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
			".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n",
			"notes/a.md":                       "# A\n",
			"scripts/check.sh":                 "#!/bin/sh\necho one\n",
		}
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, files)
		meta := testNoteMetadata(t)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)

		require.NoError(t, writeFixtureFiles(root, map[string]string{
			"scripts/check.sh": "#!/bin/sh\n# [[notes/a#^blk1]]\n",
		}))
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
	})

	t.Run("ontology_readiness invalidation", func(t *testing.T) {
		_, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		meta := testNoteMetadata(t)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)

		_, err = store.DB().ExecContext(ctx, `DELETE FROM ontology_readiness`)
		require.NoError(t, err)
		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)
		require.NotEqual(t, fp1.SchemaDigest, fp2.SchemaDigest)
		require.NotEqual(t, fp1.Digest, fp2.Digest)
	})

	t.Run("unrelated dotfiles and mtime-only touches keep fingerprint unchanged", func(t *testing.T) {
		root, vaultDef, store, _ := setupIndexedFingerprintVault(t, baseFiles)
		meta := testNoteMetadata(t)
		fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
		require.NoError(t, err)

		require.NoError(t, writeFixtureFiles(root, map[string]string{
			".DS_Store":             "finder metadata\n",
			".rhizome/runtime.json": `{"pid":123}`,
		}))
		notePath := filepath.Join(root, "notes", "a.md")
		future := time.Now().Add(5 * time.Second)
		require.NoError(t, os.Chtimes(notePath, future, future))

		fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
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
	meta := testNoteMetadata(t)
	runtimeA, err := ontologytest.Publish(ctx, meta, defA, &obsidian.Note{}, storeA)
	require.NoError(t, err)
	fpWithRuntime, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: defA, Store: storeA, Runtime: runtimeA, NoteMetadata: meta})
	require.NoError(t, err)
	fpStoreOnly, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: defA, Store: storeA, NoteMetadata: meta})
	require.NoError(t, err)
	require.Equal(t, fpWithRuntime, fpStoreOnly, "indexing and live refresh must produce identical fingerprints")

	// Identical content in a different vault root must produce the same ConfigIdentity and SchemaIdentity.
	fpOtherRoot, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: defB, Store: storeB, NoteMetadata: meta})
	require.NoError(t, err)
	require.Equal(t, fpStoreOnly.Digest, fpOtherRoot.Digest, "ConfigIdentity must not depend on absolute root %s", rootA)
	require.Equal(t, fpStoreOnly.SchemaIdentity, fpOtherRoot.SchemaIdentity)
	require.Equal(t, fpStoreOnly.SelectedChecks, fpOtherRoot.SelectedChecks)
}

func TestComputeInputFingerprintAgreesWithInvalidSchema(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		".rhizome/ontology/schema.graphql": "type Broken { missing_brace\n",
		"notes/a.md":                       "# A\n",
	}))
	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(t)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	fpIndexing, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{
		VaultDef: vaultDef, Store: store, NoteMetadata: meta,
	})
	require.NoError(t, err)
	fpLive, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{
		VaultDef: vaultDef, Store: store, NoteMetadata: meta,
	})
	require.NoError(t, err)
	require.Equal(t, fpIndexing, fpLive)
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

func TestDiskNotesMatchStore(t *testing.T) {
	ctx := t.Context()
	root, vaultDef, store, _ := setupIndexedFingerprintVault(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		"notes/a.md":          "# A\n\nBody.\n",
	})
	meta := testNoteMetadata(t)

	matched, err := DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	// Mtime-only touch with identical bytes must still match.
	notePath := filepath.Join(root, "notes", "a.md")
	future := time.Now().Add(5 * time.Second)
	require.NoError(t, os.Chtimes(notePath, future, future))
	matched, err = DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	// Content mutation before SQLite reindex must fail the disk match.
	require.NoError(t, os.WriteFile(notePath, []byte("# A\n\nSee [[Missing]].\n"), 0o644))
	matched, err = DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)

	// Restoring original content matches again; adding or deleting a note mismatches.
	require.NoError(t, os.WriteFile(notePath, []byte("# A\n\nBody.\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "b.md"), []byte("# B\n"), 0o644))
	matched, err = DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)
	require.NoError(t, os.Remove(filepath.Join(root, "notes", "b.md")))
	require.NoError(t, os.Remove(notePath))
	matched, err = DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)
}

func TestComputeInputFingerprintReadsIncludedGitPartialCloneConfig(t *testing.T) {
	ctx := t.Context()
	repoRoot := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v failed: %s", args, string(out))
	}
	runGit("init")
	require.NoError(t, writeFixtureFiles(repoRoot, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n",
		"notes/a.md":          "# A\n\nSee [[Missing]].\n",
	}))
	runGit("add", ".rhizome/config.yml", "notes/a.md")
	runGit("commit", "-m", "initial")

	// Point .git/config to an included config file so extensions.partialClone is
	// only visible through effective Git config evaluation (`git config --get`).
	includedPath := filepath.Join(repoRoot, ".git", "included.cfg")
	require.NoError(t, os.WriteFile(includedPath, []byte("# empty\n"), 0o644))
	runGit("config", "--local", "include.path", "included.cfg")

	store := openTestStore(t, repoRoot)
	vaultDef := obsidian.VaultDefinition{Path: repoRoot, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(t)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
	require.NoError(t, err)

	// Enable extensions.partialClone via the included config file without modifying .git/config.
	require.NoError(t, os.WriteFile(includedPath, []byte("[extensions]\n\tpartialClone = origin\n"), 0o644))
	fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
	require.NoError(t, err)
	require.NotEqual(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest, "effective git config from [include] must change fingerprint")
	require.NotEqual(t, fp1.Digest, fp2.Digest)

	// Clearing the included config restores the original fingerprint.
	require.NoError(t, os.WriteFile(includedPath, []byte("# empty\n"), 0o644))
	fp3, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
	require.NoError(t, err)
	require.Equal(t, fp1.Digest, fp3.Digest)
}

func TestComputeInputFingerprintExcludesCustomVaultLocalIndexPath(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		".rhizome/config.yml":       "indexPath: indexes/shared.sqlite\nnotes:\n  includes: ['notes/*.md']\n",
		"notes/a.md":                "# A\n\nBody.\n",
		"indexes/shared.sqlite":     "db-v1",
		"indexes/shared.sqlite-wal": "wal-v1",
	}))

	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(t)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	fp1, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
	require.NoError(t, err)

	// Growing the custom SQLite DB and its WAL/SHM/journal sidecars must not
	// change the validation input fingerprint (otherwise validation rejects its
	// own writes and defeats unchanged-startup reuse).
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		"indexes/shared.sqlite":         "db-v2-grown-substantially",
		"indexes/shared.sqlite-wal":     "wal-v2-grown-substantially",
		"indexes/shared.sqlite-shm":     "shm-v1",
		"indexes/shared.sqlite-journal": "journal-v1",
	}))
	fp2, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
	require.NoError(t, err)
	require.Equal(t, fp1.InternalFilesDigest, fp2.InternalFilesDigest)
	require.Equal(t, fp1.Digest, fp2.Digest)

	// Positive control: adding a sibling non-DB attachment in indexes/ still changes the fingerprint.
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		"indexes/map.png": "png-bytes",
	}))
	fp3, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{VaultDef: vaultDef, Store: store, NoteMetadata: meta})
	require.NoError(t, err)
	require.NotEqual(t, fp1.InternalFilesDigest, fp3.InternalFilesDigest)
}

func TestComputeInputFingerprintParallelDeterministicParity(t *testing.T) {
	ctx := t.Context()
	repoRoot := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v failed: %s", args, string(out))
	}
	runGit("init")
	require.NoError(t, writeFixtureFiles(repoRoot, map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md', 'starters/*/agents/AGENTS.md']\ncode:\n  enabled: false\n  scan: ['scripts/*.sh']\nvalidation:\n  default:\n    add: [link-hygiene, views, tasks, actions, companion-docs, query-recipes]\n",
		".rhizome/ignore":                  "ignored/\n",
		".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n",
		"notes/a.md":                       "# A\n\nSee [[diagram.png]] and [[ref]].\n",
		"ignored/ref.md":                   "# Ref\n",
		"assets/diagram.png":               "pngdata",
		"starters/demo/agents/AGENTS.md":   "# Starter\n",
		"starters/demo/template.yaml":      "id: demo\n",
		"scripts/check.sh":                 "#!/bin/sh\necho ok\n",
	}))
	runGit("add", ".")
	runGit("commit", "-m", "initial")

	store := openTestStore(t, repoRoot)
	vaultDef := obsidian.VaultDefinition{Path: repoRoot, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(t)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	runtime, err := ontologytest.Publish(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	opts := InputFingerprintOptions{
		VaultDef:     vaultDef,
		Store:        store,
		Runtime:      runtime,
		NoteMetadata: meta,
		BuildVersion: "parity-test",
	}
	baseline, err := ComputeInputFingerprint(ctx, opts)
	require.NoError(t, err)

	// Verify exact byte-for-byte parity of computeInternalFilesDigest against a sequential reference.
	local, err := LoadLocalConfig(repoRoot)
	require.NoError(t, err)
	seq := sha256.New()
	_, _ = seq.Write([]byte("internal-files:v2\n"))
	buf := make([]byte, 32*1024)
	for _, rel := range []string{".rhizome/config.yml", ".rhizome/ignore", ".obsidianignore"} {
		hashSingleFile(seq, repoRoot, rel, buf)
	}
	hashRepairJournalDir(seq, repoRoot, buf)
	validModules, invalidModules, modErr := assetroots.Modules(repoRoot)
	if modErr != nil {
		writeFingerprintField(seq, "modules-err", sanitizeRootError(repoRoot, modErr))
	}
	writeFingerprintField(seq, "modules-valid", strings.Join(validModules, "\x00"))
	writeFingerprintField(seq, "modules-invalid", strings.Join(invalidModules, "\x00"))
	hashRecipeAssetRoots(seq, repoRoot, buf)
	hashDefaultQueryRecipes(seq, repoRoot, buf)
	hashViewRoots(seq, repoRoot, buf)
	hashTaskRoots(seq, repoRoot, buf)
	hashActionRoots(seq, repoRoot, buf)
	hashCompanionDocTargets(seq, repoRoot)
	starterTemplates, err := hashNonNoteVaultFiles(ctx, seq, repoRoot, vaultDef, local, meta, buf)
	require.NoError(t, err)
	hashStarterTemplateFiles(seq, repoRoot, starterTemplates, buf)
	hashGitLinkEvidence(ctx, seq, repoRoot, buf)
	require.NoError(t, hashCodeScanFiles(ctx, seq, repoRoot, local, buf))
	require.Equal(t, fmt.Sprintf("sha256:%x", seq.Sum(nil)), baseline.InternalFilesDigest)

	// Verify repeated concurrent calls remain identical and race-free.
	const workers = 6
	results := make([]InputFingerprint, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = ComputeInputFingerprint(ctx, opts)
		}()
	}
	wg.Wait()
	for i := range workers {
		require.NoError(t, errs[i])
		require.Equal(t, baseline, results[i])
	}
}
