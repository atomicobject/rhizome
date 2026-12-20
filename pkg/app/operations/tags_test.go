package operations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/mocks"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func TestTags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		notes         map[string]string // notePath -> content
		expected      []TagSummary
		expectedError bool
		filterNotes   []string
		projected     []notemeta.NoteSourceSnapshot
	}{
		{
			name: "hierarchical tags example from user",
			notes: map[string]string{
				"note1.md":  "---\ntags: [a]\n---\nContent",
				"note2.md":  "#a/b",
				"note3.md":  "#a/b",
				"note4.md":  "#a/b\n#a/c",
				"note5.md":  "---\ntags: [a/c/c]\n---\nContent",
				"note6.md":  "#a/c/d",
				"note7.md":  "#a/c/d",
				"note8.md":  "#b",
				"note9.md":  "#b",
				"note10.md": "#b",
				"note11.md": "#b",
				"note12.md": "#b",
			},
			expected: []TagSummary{
				{Name: "a", IndividualCount: 1, AggregateCount: 7},
				{Name: "a/c", IndividualCount: 1, AggregateCount: 4},
				{Name: "a/c/d", IndividualCount: 2, AggregateCount: 2},
				{Name: "a/c/c", IndividualCount: 1, AggregateCount: 1},
				{Name: "a/b", IndividualCount: 3, AggregateCount: 3},
				{Name: "b", IndividualCount: 5, AggregateCount: 5},
			},
		},
		{
			name: "mixed frontmatter and hashtags",
			notes: map[string]string{
				"note1.md": "---\ntags: [project, work/meeting]\n---\nContent here",
				"note2.md": "#project/planning\nSome content",
				"note3.md": "---\ntags: work\n---\n\n#personal",
			},
			expected: []TagSummary{
				{Name: "project", IndividualCount: 1, AggregateCount: 2},
				{Name: "project/planning", IndividualCount: 1, AggregateCount: 1},
				{Name: "work", IndividualCount: 1, AggregateCount: 2},
				{Name: "work/meeting", IndividualCount: 1, AggregateCount: 1},
				{Name: "personal", IndividualCount: 1, AggregateCount: 1},
			},
		},
		{
			name: "case insensitive tags",
			notes: map[string]string{
				"note1.md": "#Project",
				"note2.md": "---\ntags: [PROJECT]\n---\nContent",
				"note3.md": "#project/Planning",
			},
			expected: []TagSummary{
				{Name: "project", IndividualCount: 2, AggregateCount: 3},
				{Name: "project/planning", IndividualCount: 1, AggregateCount: 1},
			},
		},
		{
			name:     "no tags",
			notes:    map[string]string{"note1.md": "Just content, no tags"},
			expected: []TagSummary{},
		},
		{
			name: "subset of notes",
			notes: map[string]string{
				"note1.md": "#a",
				"note2.md": "#a\n#b",
			},
			expected: []TagSummary{
				{Name: "a", IndividualCount: 1, AggregateCount: 1},
				{Name: "b", IndividualCount: 1, AggregateCount: 1},
			},
			filterNotes: []string{"note2.md"},
		},
		{
			name:      "projected tag normalization and validity",
			projected: []notemeta.NoteSourceSnapshot{{Path: paths.NormalizeNotePath("Note.md"), Tags: []string{"  Project  ", "project2024", "career-pathing", "career_pathing", "", "---", "123", "person person"}}},
			expected: []TagSummary{
				{Name: "career-pathing", IndividualCount: 1, AggregateCount: 1},
				{Name: "career_pathing", IndividualCount: 1, AggregateCount: 1},
				{Name: "project", IndividualCount: 1, AggregateCount: 1},
				{Name: "project2024", IndividualCount: 1, AggregateCount: 1},
			},
		},
		{
			name: "invalid tags filtered out",
			notes: map[string]string{
				"note1.md": "---\ntags: [\"1\", \"327\", \"person person\", \"valid-tag\"]\n---\nContent with #2 and #project tags.",
			},
			expected: []TagSummary{
				{Name: "project", IndividualCount: 1, AggregateCount: 1},
				{Name: "valid-tag", IndividualCount: 1, AggregateCount: 1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create mock managers
			vaultManager := &mocks.VaultManager{}

			// Set up mock vault definition
			vaultDef := obsidian.VaultDefinition{Name: "mock", Path: "/mock/vault"}
			vaultManager.On("Definition").Return(vaultDef, nil)

			// Run the function
			var opts []TagsOptions
			if len(tt.filterNotes) > 0 {
				opts = append(opts, TagsOptions{Notes: tt.filterNotes})
			}
			reader := factReader{facts: NewNoteFacts(tt.projected)}
			if tt.projected == nil {
				reader = newFactReader(nil, tt.notes)
			}
			result, err := Tags(vaultManager, reader, opts...)

			// Check error expectation
			if tt.expectedError && err == nil {
				t.Errorf("expected error but got none")
				return
			}
			if !tt.expectedError && err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}

			// Compare results
			if !reflect.DeepEqual(result, tt.expected) {
				t.Errorf("Tags() result mismatch\nExpected: %+v\nActual:   %+v", tt.expected, result)

				// Print detailed comparison for debugging
				t.Logf("Expected %d tags, got %d", len(tt.expected), len(result))
				for i, expected := range tt.expected {
					if i < len(result) {
						actual := result[i]
						if expected != actual {
							t.Logf("  Tag %d: expected %+v, got %+v", i, expected, actual)
						}
					} else {
						t.Logf("  Tag %d: expected %+v, got <missing>", i, expected)
					}
				}
				for i := len(tt.expected); i < len(result); i++ {
					t.Logf("  Tag %d: expected <missing>, got %+v", i, result[i])
				}
			}

			// Verify mock expectations
			vaultManager.AssertExpectations(t)
		})
	}
}

func TestTagsMixedCaseMarkdownAndUnpublishedHTML(t *testing.T) {
	t.Parallel()
	vault := &mocks.VaultManager{}
	vault.On("Definition").Return(obsidian.VaultDefinition{Name: "mock", Path: "/mock/vault"}, nil)

	note := newFactReader(nil, map[string]string{
		"Notes/Decision.MD": "#markdown",
		"Notes/Excluded.md": "#excluded",
	})

	result, err := Tags(vault, note, TagsOptions{Notes: []string{"Notes/Decision.MD", "Notes/Reference.html"}})
	require.NoError(t, err)
	require.Equal(t, []TagSummary{
		{Name: "markdown", IndividualCount: 1, AggregateCount: 1},
	}, result)
}

func countSQLiteSelectsOnStore(t *testing.T, ctx context.Context, store *semdb.Store, fn func()) int64 {
	t.Helper()
	store.DB().SetMaxOpenConns(1)
	conn, err := store.DB().Conn(ctx)
	require.NoError(t, err)
	var selects atomic.Int64
	require.NoError(t, conn.Raw(func(driverConn any) error {
		sc, ok := driverConn.(*sqlite3.SQLiteConn)
		if !ok {
			return fmt.Errorf("expected *sqlite3.SQLiteConn, got %T", driverConn)
		}
		sc.RegisterAuthorizer(func(action int, _, _, _ string) int {
			if action == sqlite3.SQLITE_SELECT {
				selects.Add(1)
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}))
	require.NoError(t, conn.Close())
	t.Cleanup(func() {
		c, err := store.DB().Conn(context.Background())
		if err != nil {
			return
		}
		_ = c.Raw(func(driverConn any) error {
			if sc, ok := driverConn.(*sqlite3.SQLiteConn); ok {
				sc.RegisterAuthorizer(nil)
			}
			return nil
		})
		_ = c.Close()
	})
	fn()
	return selects.Load()
}

func TestTagsPersistedBulkParityFilteringAndQueryCount(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	notes := map[string]string{
		"note1.md":     "---\ntags: [a, \"1\", \"327\", \"person person\", \"---\", \"valid-tag\"]\n---\nContent",
		"note2.md":     "#a/b\n#Project",
		"note3.md":     "---\ntags: [PROJECT, a/c]\n---\n#a/b",
		"note4.md":     "#a/c/d\n#project/Planning",
		"note5.md":     "---\ntags: [a/c/c]\n---\nContent",
		"note6.md":     "#b",
		"hashes.md":    "---\ntags: [\"##Topic\", \"Topic\"]\n---\nContent",
		"malformed.md": "#should-be-excluded",
		"fallback.md":  "#fallback-tag",
		"untagged.md":  "Just content with no tags",
	}
	for i := range 40 {
		notes[fmt.Sprintf("extra/n-%02d.md", i)] = fmt.Sprintf("#b\n#extra/g%02d", i%5)
	}
	for rel, content := range notes {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}

	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "tags.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	indexer := testkit.NoteMetadataIndexer(t)
	vaultDef := obsidian.VaultDefinition{Name: "test", Path: root}
	_, err = indexer.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	// Insert stale, fatal, provider-mismatched, projection-mismatched, format-mismatched,
	// hash-mismatched, non-canonical, and unregistered-extension rows directly alongside real notes.
	rt, err := indexer.FormatRuntime()
	require.NoError(t, err)
	mdProvider, ok := rt.Provider(noteformat.FormatID("markdown"))
	require.True(t, ok)
	desc := mdProvider.Descriptor()

	insertBadNote := func(path, contentHash, formatID, status, provVer, projVer, srcHash, diagCode, diagDetail, tag string) {
		res, execErr := store.DB().ExecContext(ctx,
			`INSERT INTO notes(path, title, content_hash, mtime, size, indexed_at, format_id) VALUES (?, ?, ?, 1, 10, 1, ?)`,
			path, path, contentHash, formatID,
		)
		require.NoError(t, execErr)
		id, idErr := res.LastInsertId()
		require.NoError(t, idErr)
		_, execErr = store.DB().ExecContext(ctx,
			`INSERT INTO note_projection_state(note_id, provider_version, projection_version, source_content_hash, status, diagnostic_code, diagnostic_detail, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 1)`,
			id, provVer, projVer, srcHash, status, diagCode, diagDetail,
		)
		require.NoError(t, execErr)
		_, execErr = store.DB().ExecContext(ctx, `INSERT INTO note_tags(note_id, tag_norm) VALUES (?, ?)`, id, tag)
		require.NoError(t, execErr)
	}
	// Corrupt one note's payload (must be excluded just like LookupFact decode failure)
	// and remove another note's payload (must fall back to note_tags just like NewPersistedNoteFacts).
	_, err = store.DB().ExecContext(ctx, `UPDATE note_projection_payloads SET payload_json = '[]' WHERE note_id = (SELECT id FROM notes WHERE path = 'malformed.md')`)
	require.NoError(t, err)
	_, err = store.DB().ExecContext(ctx, `DELETE FROM note_projection_payloads WHERE note_id = (SELECT id FROM notes WHERE path = 'fallback.md')`)
	require.NoError(t, err)

	insertBadNote("bad/stale.md", "h1", "markdown", "stale", "", "", "", "", "", "bad-stale")
	insertBadNote("bad/fatal.md", "h2", "markdown", "fatal", desc.ProviderVersion, desc.ProjectionVersion, "h2", "err", "boom", "bad-fatal")
	insertBadNote("bad/old-provider.md", "h3", "markdown", "current", "old-provider", desc.ProjectionVersion, "h3", "", "", "bad-provider")
	insertBadNote("bad/old-projection.md", "h4", "markdown", "current", desc.ProviderVersion, "old-projection", "h4", "", "", "bad-projection")
	insertBadNote("bad/wrong-format.md", "h5", "html", "current", desc.ProviderVersion, desc.ProjectionVersion, "h5", "", "", "bad-format")
	insertBadNote("bad/hash-drift.md", "h6", "markdown", "current", desc.ProviderVersion, desc.ProjectionVersion, "other-hash", "", "", "bad-hash")
	insertBadNote("bad/unregistered.unknown", "h8", "markdown", "current", desc.ProviderVersion, desc.ProjectionVersion, "h8", "", "", "bad-unknown")

	vault := &mocks.VaultManager{}
	vault.On("Definition").Return(vaultDef, nil)

	// Compare bulk path directly against a pre-inventoried lazy reader that takes
	// the exact baseline Paths() + per-note LookupFact() code path.
	var expected []TagSummary
	baselineSelects := countSQLiteSelectsOnStore(t, ctx, store, func() {
		baselineLazy := LazyPersistedNoteFacts(ctx, indexer, store)
		require.NotEmpty(t, baselineLazy.Paths())
		expected, err = Tags(vault, factReader{facts: baselineLazy})
		require.NoError(t, err)
	})
	require.NotEmpty(t, expected)

	// Verify both "##Topic" -> "#topic" and "Topic" -> "topic" are preserved,
	// malformed payload is excluded, and missing-payload fallback is included.
	byName := make(map[string]TagSummary, len(expected))
	for _, s := range expected {
		byName[s.Name] = s
	}
	require.Equal(t, 1, byName["#topic"].IndividualCount)
	require.Equal(t, 1, byName["topic"].IndividualCount)
	require.Equal(t, 1, byName["fallback-tag"].IndividualCount)
	require.NotContains(t, byName, "should-be-excluded")

	var actual []TagSummary
	bulkSelects := countSQLiteSelectsOnStore(t, ctx, store, func() {
		lazyReader := factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)}
		actual, err = Tags(vault, lazyReader)
		require.NoError(t, err)
	})
	require.Equal(t, expected, actual)
	// Single SQL statement (constant SQLITE_SELECT authorizer callbacks across its
	// subqueries), independent of the 50 indexed notes (baseline executes >300).
	require.Greater(t, baselineSelects, int64(100))
	require.LessOrEqual(t, bulkSelects, int64(6))

	// Non-canonical path rows are also excluded cleanly by ProjectionDescriptorMatches.
	insertBadNote("./bad/noncanonical.md", "h7", "markdown", "current", desc.ProviderVersion, desc.ProjectionVersion, "h7", "", "", "bad-noncanonical")
	afterNonCanonical, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)})
	require.NoError(t, err)
	require.Equal(t, expected, afterNonCanonical)
	vault.AssertExpectations(t)
}

func TestTagsPersistedSubsetDuplicatesReadinessOverlayAndErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "note1.md"), []byte("#alpha\n#alpha/sub"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note2.md"), []byte("#beta"), 0o644))

	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "tags-edge.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	indexer := testkit.NoteMetadataIndexer(t)
	vaultDef := obsidian.VaultDefinition{Name: "test", Path: root}
	_, err = indexer.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	vault := &mocks.VaultManager{}
	vault.On("Definition").Return(vaultDef, nil)

	// 1. Duplicate paths in subset input must preserve duplicate-count semantics
	// for both in-memory and persisted NoteFacts.
	memReader := newProjectedFilesystemFactReader(t, vaultDef, &obsidian.Note{})
	lazyReader := factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)}
	dupOpts := TagsOptions{Notes: []string{"note1.md", "./note1.md"}}
	wantDup, err := Tags(vault, memReader, dupOpts)
	require.NoError(t, err)
	gotDup, err := Tags(vault, lazyReader, dupOpts)
	require.NoError(t, err)
	require.Equal(t, []TagSummary{
		{Name: "alpha", IndividualCount: 2, AggregateCount: 2},
		{Name: "alpha/sub", IndividualCount: 2, AggregateCount: 2},
	}, gotDup)
	require.Equal(t, wantDup, gotDup)

	// 2. Invalid/escaping path mixed with a valid path in subset must not fail the valid path.
	gotMixed, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)}, TagsOptions{Notes: []string{"note1.md", "../escape.md"}})
	require.NoError(t, err)
	require.Equal(t, []TagSummary{
		{Name: "alpha", IndividualCount: 1, AggregateCount: 1},
		{Name: "alpha/sub", IndividualCount: 1, AggregateCount: 1},
	}, gotMixed)

	// 3. Request-local caching must be honored both when LookupFact ran before Tags
	// and when the same LazyPersistedNoteFacts reader is reused across repeated Tags calls.
	overlayFacts := LazyPersistedNoteFacts(ctx, indexer, store)
	cached, ok := overlayFacts.LookupFact("note1.md")
	require.True(t, ok)
	require.NotEmpty(t, cached.Tags)
	repeatedFacts := LazyPersistedNoteFacts(ctx, indexer, store)
	firstBulk, err := Tags(vault, factReader{facts: repeatedFacts})
	require.NoError(t, err)
	// Re-index note1.md with a different tag after caching; a fresh bulk read sees
	// gamma, while both the lookup-overlay reader and the repeated-call reader retain
	// their initial request-local results.
	require.NoError(t, os.WriteFile(filepath.Join(root, "note1.md"), []byte("#gamma"), 0o644))
	_, err = indexer.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	gotOverlay, err := Tags(vault, factReader{facts: overlayFacts})
	require.NoError(t, err)
	require.Equal(t, []TagSummary{
		{Name: "alpha", IndividualCount: 1, AggregateCount: 1},
		{Name: "alpha/sub", IndividualCount: 1, AggregateCount: 1},
		{Name: "beta", IndividualCount: 1, AggregateCount: 1},
	}, gotOverlay)
	secondBulk, err := Tags(vault, factReader{facts: repeatedFacts})
	require.NoError(t, err)
	require.Equal(t, firstBulk, secondBulk)

	// Fresh bulk read observes the updated index.
	gotUpdated, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)})
	require.NoError(t, err)
	require.Equal(t, []TagSummary{
		{Name: "beta", IndividualCount: 1, AggregateCount: 1},
		{Name: "gamma", IndividualCount: 1, AggregateCount: 1},
	}, gotUpdated)

	// 4. Clearing global metadata readiness (as ownership transitions do) gates unfiltered
	// reads while preserving subset exact-path durability and pre-captured inventory overlays.
	inventoriedFacts := LazyPersistedNoteFacts(ctx, indexer, store)
	require.Equal(t, []string{"note1.md", "note2.md"}, inventoriedFacts.Paths())

	_, err = store.ApplyOwnershipTransitions(ctx, []semdb.OwnershipTransition{{Path: "unrelated.md", Target: semdb.OwnershipTargetUnowned}})
	require.NoError(t, err)

	gotInventoriedOverlay, err := Tags(vault, factReader{facts: inventoriedFacts})
	require.NoError(t, err)
	require.Equal(t, []TagSummary{
		{Name: "beta", IndividualCount: 1, AggregateCount: 1},
		{Name: "gamma", IndividualCount: 1, AggregateCount: 1},
	}, gotInventoriedOverlay)

	unreadyAll, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)})
	require.NoError(t, err)
	require.Empty(t, unreadyAll)

	unreadySubset, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)}, TagsOptions{Notes: []string{"note2.md"}})
	require.NoError(t, err)
	require.Equal(t, []TagSummary{{Name: "beta", IndividualCount: 1, AggregateCount: 1}}, unreadySubset)

	// 5. Non-store reader, nil store, unconfigured indexer, canceled context, and vault errors.
	plainTags, err := Tags(vault, &obsidian.Note{})
	require.NoError(t, err)
	require.Empty(t, plainTags)

	nilStoreTags, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, nil)})
	require.NoError(t, err)
	require.Empty(t, nilStoreTags)

	badIndexerTags, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(ctx, notemeta.Indexer{}, store)})
	require.NoError(t, err)
	require.Empty(t, badIndexerTags)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	canceledTags, err := Tags(vault, factReader{facts: LazyPersistedNoteFacts(canceled, indexer, store)})
	require.NoError(t, err)
	require.Empty(t, canceledTags)

	errVault := &mocks.VaultManager{}
	errVault.On("Definition").Return(obsidian.VaultDefinition{}, errors.New("vault unavailable"))
	_, err = Tags(errVault, factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)})
	require.EqualError(t, err, "vault unavailable")
	errVault.AssertExpectations(t)
}
