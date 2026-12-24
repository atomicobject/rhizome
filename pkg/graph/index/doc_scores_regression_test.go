package graphindex

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

// recordIntelDocSectionColumnReads pins store to one SQLite connection and
// records every column read from intel_doc_sections via SQLite's authorizer.
func recordIntelDocSectionColumnReads(t *testing.T, store *semdb.Store) (func() []string, func()) {
	t.Helper()
	store.DB().SetMaxOpenConns(1)
	conn, err := store.DB().Conn(context.Background())
	require.NoError(t, err)

	var (
		mu   sync.Mutex
		cols = map[string]struct{}{}
	)
	require.NoError(t, conn.Raw(func(driverConn any) error {
		sc, ok := driverConn.(*sqlite3.SQLiteConn)
		require.True(t, ok, "expected *sqlite3.SQLiteConn, got %T", driverConn)
		sc.RegisterAuthorizer(func(action int, arg1, arg2, _ string) int {
			if action == sqlite3.SQLITE_READ && strings.EqualFold(arg1, "intel_doc_sections") && arg2 != "" {
				mu.Lock()
				cols[strings.ToLower(arg2)] = struct{}{}
				mu.Unlock()
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}))
	// Return connection to the pool so subsequent Store queries reuse it.
	require.NoError(t, conn.Close())

	readCols := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, 0, len(cols))
		for c := range cols {
			out = append(out, c)
		}
		sort.Strings(out)
		return out
	}
	cleanup := func() {
		c, err := store.DB().Conn(context.Background())
		if err == nil {
			_ = c.Raw(func(driverConn any) error {
				if sc, ok := driverConn.(*sqlite3.SQLiteConn); ok {
					sc.RegisterAuthorizer(nil)
				}
				return nil
			})
			_ = c.Close()
		}
	}
	return readCols, cleanup
}

func seedLargeSectionsFixture(tb testing.TB, noteCount, sectionsPerNote, bodyBytes int) (*semdb.Store, string) {
	tb.Helper()
	ctx := context.Background()
	root := tb.TempDir()
	dbPath := filepath.Join(tb.TempDir(), "bench.sqlite")
	store, err := semdb.Open(dbPath)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = store.Close() })

	now := time.Now().Unix()
	body := strings.Repeat("x", bodyBytes)

	// Seed a few code files with anchors and call edges.
	codeCount := max(4, noteCount/20)
	for i := range codeCount {
		codePath := fmt.Sprintf("pkg/mod%03d.go", i)
		anchor := codeanchor.IntelAnchor{
			AnchorID:    fmt.Sprintf("anc-%03d", i),
			Lang:        "go",
			Kind:        "function",
			Path:        codePath,
			Symbol:      fmt.Sprintf("Fn%03d", i),
			Fingerprint: "fp",
			StartLine:   1,
			EndLine:     10,
			UpdatedAt:   now,
		}
		var edges []codeanchor.IntelEdge
		if i > 0 {
			edges = append(edges, codeanchor.IntelEdge{
				SrcID: anchor.AnchorID,
				DstID: fmt.Sprintf("anc-%03d", i-1),
				Kind:  "calls",
			})
		}
		require.NoError(tb, store.ReplaceIntelCodeFile(ctx, codePath, []codeanchor.IntelAnchor{anchor}, edges, nil))
	}

	// Seed notes with many large sections, links, mentions, orphans, and non-current projections.
	noteRows := make([]semdb.NoteMetadataRow, 0, noteCount+3)
	wikiEdges := make([]semdb.GraphDocEdgeRow, 0, noteCount)
	sectionReps := make([]codeanchor.IntelDocReplace, 0, noteCount+2)

	for i := range noteCount {
		notePath := fmt.Sprintf("notes/note-%04d.md", i)
		hash := fmt.Sprintf("hash-%04d", i)
		noteRows = append(noteRows, semdb.NoteMetadataRow{
			Path:        notePath,
			ContentHash: hash,
			Mtime:       now,
			Size:        int64(sectionsPerNote * bodyBytes),
			FormatID:    "markdown",
			Projection: semdb.NoteProjectionState{
				ProviderVersion:   "markdown-provider-v1",
				ProjectionVersion: "markdown-projection-v3",
				SourceContentHash: hash,
				Status:            semdb.NoteProjectionStatusCurrent,
				UpdatedAt:         now,
			},
		})
		secs := make([]codeanchor.IntelDocSection, 0, sectionsPerNote)
		for j := range sectionsPerNote {
			secs = append(secs, codeanchor.IntelDocSection{
				SectionID:   fmt.Sprintf("%s#s%03d", notePath, j),
				Path:        notePath,
				Title:       fmt.Sprintf("Section %d of %d", j, i),
				Level:       2,
				StartByte:   int64(j * (bodyBytes + 16)),
				EndByte:     int64((j+1)*(bodyBytes+16) - 1),
				Content:     body,
				Fingerprint: fmt.Sprintf("fp-%04d-%03d", i, j),
				UpdatedAt:   now,
			})
		}
		var mentions []codeanchor.IntelEdge
		if i%5 == 0 {
			mentions = append(mentions, codeanchor.IntelEdge{
				SrcID: secs[0].SectionID,
				DstID: fmt.Sprintf("anc-%03d", i%codeCount),
				Kind:  "mentions",
			})
		}
		sectionReps = append(sectionReps, codeanchor.IntelDocReplace{
			Path:     notePath,
			Sections: secs,
			Mentions: mentions,
		})
		// Leave every 10th note as an isolated node without links.
		if i%10 != 0 && i+1 < noteCount && (i+1)%10 != 0 {
			wikiEdges = append(wikiEdges, semdb.GraphDocEdgeRow{
				SrcPath: notePath,
				DstPath: fmt.Sprintf("notes/note-%04d.md", i+1),
				Kind:    semdb.GraphDocEdgeKindWikilink,
			})
		}
	}

	// Add stale and fatal notes with sections to verify eligibility filtering.
	stalePath := "notes/stale.md"
	fatalPath := "notes/fatal.md"
	noSectionsPath := "notes/metadata-only.md"
	noteRows = append(noteRows,
		semdb.NoteMetadataRow{
			Path:        stalePath,
			ContentHash: "stale-hash",
			Mtime:       now,
			Size:        int64(bodyBytes),
			FormatID:    "markdown",
			Projection: semdb.NoteProjectionState{
				ProviderVersion:   "markdown-provider-v1",
				ProjectionVersion: "markdown-projection-v3",
				SourceContentHash: "stale-hash",
				Status:            semdb.NoteProjectionStatusStale,
				UpdatedAt:         now,
			},
		},
		semdb.NoteMetadataRow{
			Path:        fatalPath,
			ContentHash: "fatal-hash",
			Mtime:       now,
			Size:        int64(bodyBytes),
			FormatID:    "markdown",
			Projection: semdb.NoteProjectionState{
				ProviderVersion:   "markdown-provider-v1",
				ProjectionVersion: "markdown-projection-v3",
				SourceContentHash: "fatal-hash",
				Status:            semdb.NoteProjectionStatusFatal,
				DiagnosticCode:    "parse_failed",
				DiagnosticDetail:  "broken",
				UpdatedAt:         now,
			},
		},
		semdb.NoteMetadataRow{
			Path:        noSectionsPath,
			ContentHash: "meta-only-hash",
			Mtime:       now,
			Size:        10,
			FormatID:    "markdown",
			Projection: semdb.NoteProjectionState{
				ProviderVersion:   "markdown-provider-v1",
				ProjectionVersion: "markdown-projection-v3",
				SourceContentHash: "meta-only-hash",
				Status:            semdb.NoteProjectionStatusCurrent,
				UpdatedAt:         now,
			},
		},
	)
	for _, extraPath := range []string{stalePath, fatalPath} {
		sectionReps = append(sectionReps, codeanchor.IntelDocReplace{
			Path: extraPath,
			Sections: []codeanchor.IntelDocSection{{
				SectionID:   extraPath + "#s0",
				Path:        extraPath,
				Title:       "Extra",
				Level:       1,
				StartByte:   0,
				EndByte:     int64(bodyBytes),
				Content:     body,
				Fingerprint: "fp-extra",
				UpdatedAt:   now,
			}},
		})
	}

	require.NoError(tb, store.ReplaceIntelDocSectionsBatch(ctx, sectionReps))
	require.NoError(tb, store.ReplaceNoteMetadataSnapshot(ctx, semdb.NoteMetadataSnapshot{
		State:         semdb.NoteMetadataState{NotesHash: "nh", RawNotesHash: "rnh", LoadedAt: now, Ready: true},
		Notes:         noteRows,
		WikilinkEdges: wikiEdges,
	}))
	return store, root
}

func TestComputeDocScores_SQLGuardNoSectionBodyReadsAndEligibilityParity(t *testing.T) {
	ctx := context.Background()
	store, root := seedLargeSectionsFixture(t, 25, 4, 2048)

	// Add a raw unnormalized section path (./notes/note-0000.md) and an isolated
	// orphan note with no links or mentions directly in SQLite to verify path
	// normalization deduplication and unlinked-note inclusion.
	now := time.Now().Unix()
	_, err := store.DB().ExecContext(ctx, `
		INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord)
		VALUES ('dup-unnorm', './notes/note-0000.md', 'Unnorm', 1, 0, 10, ?, 'fp-unnorm', ?, 0)
	`, strings.Repeat("u", 2048), now)
	require.NoError(t, err)
	orphanPath := "notes/isolated-orphan.md"
	require.NoError(t, store.ReplaceIntelDocSections(ctx, orphanPath, []codeanchor.IntelDocSection{{
		SectionID: orphanPath + "#s0", Path: orphanPath, Title: "Orphan", Level: 1,
		StartByte: 0, EndByte: 2048, Content: strings.Repeat("o", 2048), Fingerprint: "fp-orphan", UpdatedAt: now,
	}}, nil, nil))
	_, err = store.DB().ExecContext(ctx, `
		INSERT INTO notes(path, title, content_hash, indexer_version, mtime, size, indexed_at, format_id)
		VALUES (?, 'Orphan', 'orphan-hash', 'v1', ?, 2048, ?, 'markdown')
	`, orphanPath, now, now)
	require.NoError(t, err)
	_, err = store.DB().ExecContext(ctx, `
		INSERT INTO note_projection_state(note_id, provider_version, projection_version, source_content_hash, status, updated_at)
		SELECT id, 'markdown-provider-v1', 'markdown-projection-v3', 'orphan-hash', 'current', ? FROM notes WHERE path = ?
	`, now, orphanPath)
	require.NoError(t, err)

	opts := DocScoresOptions{
		WikilinkOptions: markdownsyntax.DefaultWikilinkOptions,
		VaultRoot:       root,
	}

	// Verify IntelNotePaths produces the exact same normalized path set as full IntelDocSections.
	vaultPaths, _ := paths.NewVaultPaths(root)
	fullSections, err := store.IntelDocSections(ctx)
	require.NoError(t, err)
	wantPathSet := make(map[string]struct{})
	for _, s := range fullSections {
		if p := vaultPaths.NormalizeDocPath(s.Path); p != "" {
			wantPathSet[p] = struct{}{}
		}
	}
	rawPaths, err := store.IntelNotePaths(ctx)
	require.NoError(t, err)
	gotPathSet := make(map[string]struct{}, len(rawPaths))
	for _, p := range rawPaths {
		if np := vaultPaths.NormalizeDocPath(p); np != "" {
			gotPathSet[np] = struct{}{}
		}
	}
	require.Equal(t, wantPathSet, gotPathSet)

	readCols, cleanup := recordIntelDocSectionColumnReads(t, store)
	defer cleanup()

	got, err := ComputeDocScores(ctx, store, opts)
	require.NoError(t, err)

	// SQL work/shape guard: ComputeDocScores and its entire GraphFacts call chain
	// must read only path/id from intel_doc_sections, never section bodies or metadata.
	cols := readCols()
	require.Contains(t, cols, "path", "authorizer must observe intel_doc_sections.path read")
	for _, col := range cols {
		require.True(t, slices.Contains([]string{"id", "path"}, col),
			"ComputeDocScores read disallowed intel_doc_sections column %q (all read columns: %v)", col, cols)
	}

	// Explicitly assert eligibility, orphan notes, normalization, and non-section notes.
	byPath := make(map[string]semdb.GraphDocScore, len(got))
	for _, s := range got {
		byPath[s.DocPath] = s
	}
	// Isolated note with sections + current metadata is present with zero degree.
	require.Contains(t, byPath, "notes/note-0000.md")
	require.Equal(t, "note", byPath["notes/note-0000.md"].DocType)
	require.NotContains(t, byPath, "./notes/note-0000.md", "unnormalized duplicate path must collapse")

	orphan := byPath[orphanPath]
	require.Equal(t, "note", orphan.DocType)
	require.Equal(t, 0, orphan.Inbound)
	require.Equal(t, 0, orphan.Outbound)
	require.Equal(t, 0.0, orphan.Hub)
	require.Equal(t, 0.0, orphan.Authority)
	require.Equal(t, orphanPath, orphan.Community)

	// Stale, fatal, and metadata-only (no sections, no edges) notes must stay excluded.
	require.NotContains(t, byPath, "notes/stale.md")
	require.NotContains(t, byPath, "notes/fatal.md")
	require.NotContains(t, byPath, "notes/metadata-only.md")
}

func TestComputeDocScores_ExcludesMismatchedHashAndNotReadyMetadata(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := semdb.Open(filepath.Join(t.TempDir(), "eligibility.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now().Unix()
	for _, p := range []string{"notes/ok.md", "notes/mismatch.md", "notes/empty-content-hash.md"} {
		require.NoError(t, store.ReplaceIntelDocSections(ctx, p, []codeanchor.IntelDocSection{{
			SectionID:   p + "#s0",
			Path:        p,
			Title:       "T",
			Level:       1,
			Content:     strings.Repeat("b", 4096),
			Fingerprint: "fp",
			UpdatedAt:   now,
		}}, nil, nil))
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, semdb.NoteMetadataSnapshot{
		State: semdb.NoteMetadataState{NotesHash: "nh", RawNotesHash: "rnh", LoadedAt: now, Ready: true},
		Notes: []semdb.NoteMetadataRow{
			{Path: "notes/ok.md", ContentHash: "h1", Mtime: now, Size: 1, FormatID: "markdown", Projection: semdb.NoteProjectionState{ProviderVersion: "p", ProjectionVersion: "v", SourceContentHash: "h1", Status: semdb.NoteProjectionStatusCurrent, UpdatedAt: now}},
			{Path: "notes/mismatch.md", ContentHash: "h2", Mtime: now, Size: 1, FormatID: "markdown", Projection: semdb.NoteProjectionState{ProviderVersion: "p", ProjectionVersion: "v", SourceContentHash: "h2", Status: semdb.NoteProjectionStatusCurrent, UpdatedAt: now}},
			{Path: "notes/empty-content-hash.md", ContentHash: "h3", Mtime: now, Size: 1, FormatID: "markdown", Projection: semdb.NoteProjectionState{ProviderVersion: "p", ProjectionVersion: "v", SourceContentHash: "h3", Status: semdb.NoteProjectionStatusCurrent, UpdatedAt: now}},
		},
	}))
	// Mutate content_hash to create a projection/source hash mismatch without breaking SQL CHECK constraints.
	_, err = store.DB().ExecContext(ctx, `UPDATE notes SET content_hash = 'different' WHERE path = 'notes/mismatch.md'`)
	require.NoError(t, err)
	_, err = store.DB().ExecContext(ctx, `UPDATE notes SET content_hash = '' WHERE path = 'notes/empty-content-hash.md'`)
	require.NoError(t, err)

	opts := DocScoresOptions{WikilinkOptions: markdownsyntax.DefaultWikilinkOptions, VaultRoot: root}
	scores, err := ComputeDocScores(ctx, store, opts)
	require.NoError(t, err)
	require.Len(t, scores, 1)
	require.Equal(t, "notes/ok.md", scores[0].DocPath)

	// When note_metadata_state.ready = 0, no note nodes are eligible.
	_, err = store.DB().ExecContext(ctx, `UPDATE note_metadata_state SET ready = 0`)
	require.NoError(t, err)
	scores, err = ComputeDocScores(ctx, store, opts)
	require.NoError(t, err)
	require.Empty(t, scores)
}

func BenchmarkComputeDocScoresLargeSections(b *testing.B) {
	cases := []struct {
		name            string
		notes           int
		sectionsPerNote int
		bodyBytes       int
	}{
		{name: "small_control_200n_16s_256B", notes: 200, sectionsPerNote: 16, bodyBytes: 256},
		{name: "large_bodies_200n_16s_16KiB", notes: 200, sectionsPerNote: 16, bodyBytes: 16 * 1024},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			store, root := seedLargeSectionsFixture(b, tc.notes, tc.sectionsPerNote, tc.bodyBytes)
			opts := DocScoresOptions{
				WikilinkOptions: markdownsyntax.DefaultWikilinkOptions,
				VaultRoot:       root,
			}
			ctx := context.Background()

			first, err := ComputeDocScores(ctx, store, opts)
			require.NoError(b, err)
			require.NotEmpty(b, first)

			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				scores, err := ComputeDocScores(ctx, store, opts)
				if err != nil {
					b.Fatal(err)
				}
				if len(scores) != len(first) {
					b.Fatalf("score count mismatch: got %d want %d", len(scores), len(first))
				}
			}
		})
	}
}
