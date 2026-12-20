package store

import (
	"context"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestIndexedCodeNoteRefs_MultiOccurrenceAndLegacyFallback(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "code-note-refs.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	metaA, err := codeanchor.EncodeDocLinkOccurrences([]codeanchor.CodeNoteRefOccurrence{
		{Line: 4, Kind: "wikilink", Fragment: "Scope", RawTarget: "Spec#Scope", Snippet: "// See [[Spec#Scope]] and [spec](docs/Spec.md#^b1)"},
		{Line: 4, Kind: "mdlink", Fragment: "^b1", RawTarget: "docs/Spec.md#^b1", Snippet: "// See [[Spec#Scope]] and [spec](docs/Spec.md#^b1)"},
		{Line: 19, Kind: "mention", RawTarget: "Spec", Snippet: "// @Spec handles retries"},
	})
	require.NoError(t, err)

	require.NoError(t, store.ReplaceDocLinksWithInputsForPath(ctx, "src/main.go", []codeanchor.DocLink{{
		SrcType:   "code",
		SrcPath:   "src/main.go",
		DstKind:   "note",
		DstPath:   "docs/Spec.md",
		Lang:      "go",
		Snippet:   "// See [[Spec#Scope]] and [spec](docs/Spec.md#^b1)",
		MetaJSON:  metaA,
		UpdatedAt: 100,
	}}, []string{"Spec", "spec.md", "FutureNote"}))

	// Seed a legacy row without meta_json to verify graceful 1-occurrence fallback.
	require.NoError(t, store.ReplaceDocLinksForPath(ctx, "src/legacy.go", []codeanchor.DocLink{{
		SrcType:   "code",
		SrcPath:   "src/legacy.go",
		DstKind:   "note",
		DstPath:   "docs/Spec.md",
		Lang:      "go",
		Snippet:   "// legacy snippet",
		MetaJSON:  "",
		UpdatedAt: 90,
	}}))

	byFiles, err := store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/main.go", "src/legacy.go"})
	require.NoError(t, err)
	require.Len(t, byFiles["src/main.go"], 3)
	require.Equal(t, codeanchor.IndexedCodeNoteRef{
		CodePath:  "src/main.go",
		NotePath:  "docs/Spec.md",
		Lang:      "go",
		Line:      4,
		Kind:      "wikilink",
		Fragment:  "Scope",
		RawTarget: "Spec#Scope",
		Snippet:   "// See [[Spec#Scope]] and [spec](docs/Spec.md#^b1)",
		UpdatedAt: 100,
	}, byFiles["src/main.go"][0])
	require.Equal(t, "mdlink", byFiles["src/main.go"][1].Kind)
	require.Equal(t, "^b1", byFiles["src/main.go"][1].Fragment)
	require.Equal(t, 4, byFiles["src/main.go"][1].Line)
	require.Equal(t, "mention", byFiles["src/main.go"][2].Kind)
	require.Equal(t, 19, byFiles["src/main.go"][2].Line)

	require.Len(t, byFiles["src/legacy.go"], 1)
	require.Equal(t, "// legacy snippet", byFiles["src/legacy.go"][0].Snippet)

	byNotes, err := store.IndexedCodeNoteRefsForNotes(ctx, []string{"docs/Spec.md"})
	require.NoError(t, err)
	require.Len(t, byNotes["docs/Spec.md"], 4)

	counts, err := store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"docs/Spec.md": 4}, counts)

	// Input lookups work case-insensitively.
	sources, err := store.CodeLinkInputSources(ctx, []string{"FUTURENOTE"})
	require.NoError(t, err)
	require.Equal(t, []string{"src/main.go"}, sources)

	allSources, err := store.AllCodeLinkInputSources(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/main.go"}, allSources)

	// Deleting note doc links removes doc_links while keeping code_link_inputs intact.
	require.NoError(t, store.DeleteCodeDocLinksByNotePaths(ctx, []string{"docs/Spec.md"}))
	countsAfterDelete, err := store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, countsAfterDelete)
	sourcesStillPresent, err := store.CodeLinkInputSources(ctx, []string{"spec"})
	require.NoError(t, err)
	require.Equal(t, []string{"src/main.go"}, sourcesStillPresent)
}

func TestCodeRefFilesCRUDAndCentralizedCleanup(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "code-ref-files.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	has, err := store.HasCodeRefFiles(ctx)
	require.NoError(t, err)
	require.False(t, has)

	// Clearing when empty must not advance write_generation.
	genBefore, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.NoError(t, store.ClearAllCodeRefFiles(ctx))
	genAfter, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, genBefore, genAfter)

	require.NoError(t, store.UpsertCodeRefFilesBatch(ctx, []CodeRefFileRow{
		{Path: "src/lib.rs", Mtime: 1001, Size: 42, ContentHash: "h1", IndexerVersion: codeanchor.IndexerVersion, UpdatedAt: 10},
		{Path: "scripts/run.sh", Mtime: 1002, Size: 20, ContentHash: "h2", IndexerVersion: codeanchor.IndexerVersion, UpdatedAt: 10},
	}))
	require.NoError(t, store.ReplaceDocLinksForPathsBatch(ctx, []codeanchor.DocLinksBatch{
		{
			SrcPath:   "src/lib.rs",
			Links:     []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/lib.rs", DstKind: "note", DstPath: "docs/A.md", UpdatedAt: 10}},
			InputKeys: []string{"a"},
		},
		{
			SrcPath:   "scripts/run.sh",
			Links:     []codeanchor.DocLink{{SrcType: "code", SrcPath: "scripts/run.sh", DstKind: "note", DstPath: "docs/B.md", UpdatedAt: 10}},
			InputKeys: []string{"b"},
		},
	}))

	loaded, err := store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.Len(t, loaded, 2)
	require.Equal(t, int64(1001), loaded["src/lib.rs"].Mtime)

	// DeleteFile clears code_ref_files, doc_links, and code_link_inputs.
	require.NoError(t, store.DeleteFile(ctx, "src/lib.rs"))
	loaded, err = store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.NotContains(t, loaded, "src/lib.rs")
	require.Contains(t, loaded, "scripts/run.sh")
	srcs, err := store.CodeLinkInputSources(ctx, []string{"a"})
	require.NoError(t, err)
	require.Empty(t, srcs)

	// ClearAllCodeRefFiles removes remaining code_ref_files and their doc_links + code_link_inputs.
	require.NoError(t, store.ClearAllCodeRefFiles(ctx))
	has, err = store.HasCodeRefFiles(ctx)
	require.NoError(t, err)
	require.False(t, has)
	allSrcs, err := store.AllCodeLinkInputSources(ctx)
	require.NoError(t, err)
	require.Empty(t, allSrcs)
	counts, err := store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, counts)
}

func TestSchemaV81ToV82UpgradePreservesEmbeddingsAndAddsCodeRefTables(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade-v81-v82.sqlite")

	v81, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 81)
	require.NoError(t, err)

	// Seed an existing v81 code file, legacy doc_link, and cached embedding vector.
	_, err = v81.db.ExecContext(ctx, `INSERT INTO files(path, lang, hash, indexer_version, parse_status, mtime) VALUES ('src/app.go', 'go', 'hash1', 'v1.18.0', 'ok', 100)`)
	require.NoError(t, err)
	_, err = v81.db.ExecContext(ctx, `INSERT INTO doc_links(src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at) VALUES ('code', 'src/app.go', '', 'note', '', 'notes/Spec.md', '', '', '// [[Spec]]', '', 100)`)
	require.NoError(t, err)
	_, err = v81.db.ExecContext(ctx, `INSERT INTO intel_embedding_cache(provider, model, dimensions, text_hash, vector, format) VALUES ('local', 'test-model', 2, 'vec-hash-1', X'0000803f00000000', 'v1')`)
	require.NoError(t, err)
	require.NoError(t, v81.Close())

	// Reopen at schema v82.
	v82, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = v82.Close() })

	var version int
	require.NoError(t, v82.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, currentSchemaVersion, version)

	// Cached embedding vector survives untouched.
	var cachedCount int
	require.NoError(t, v82.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embedding_cache WHERE text_hash = 'vec-hash-1'`).Scan(&cachedCount))
	require.Equal(t, 1, cachedCount)

	// Legacy doc_link is still readable with 1-occurrence fallback.
	counts, err := v82.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"notes/Spec.md": 1}, counts)

	// New v82 tables are usable immediately.
	has, err := v82.HasCodeRefFiles(ctx)
	require.NoError(t, err)
	require.False(t, has)
	allInputs, err := v82.AllCodeLinkInputSources(ctx)
	require.NoError(t, err)
	require.Empty(t, allInputs)
	pending, err := v82.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)

	var idxCount int
	require.NoError(t, v82.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_doc_links_src_path'`).Scan(&idxCount))
	require.Equal(t, 1, idxCount)
}

func TestCodeLinkRescanQueueAndAtomicStoreSyncAPIs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "code-link-rescan.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Seed an initial note metadata snapshot so ApplyNoteMetadataDelta has LoadedAt > 0.
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "h0", RawNotesHash: "r0", LoadedAt: 10, Ready: true},
		Notes: []NoteMetadataRow{{Path: "notes/A.md", Title: "A", ContentHash: "ca", IndexedAt: 10}},
	}))

	// Seed files, code_ref_files, doc_links, and code_link_inputs.
	_, err = store.db.ExecContext(ctx, `INSERT INTO files(path, lang, hash, indexer_version, parse_status, mtime) VALUES ('src/app.go', 'go', 'hash-go', 'v1', 'ok', 100), ('src/other.go', 'go', 'hash-other', 'v1', 'ok', 100)`)
	require.NoError(t, err)
	require.NoError(t, store.ReplaceDocLinksForPathsBatch(ctx, []codeanchor.DocLinksBatch{
		{
			SrcPath:   "src/app.go",
			Links:     []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/app.go", DstKind: "note", DstPath: "notes/A.md", UpdatedAt: 10}},
			InputKeys: []string{"a", "alpha"},
		},
		{
			SrcPath:   "src/other.go",
			Links:     []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/other.go", DstKind: "note", DstPath: "notes/B.md", UpdatedAt: 10}},
			InputKeys: []string{"b", "beta"},
		},
		{
			SrcPath:   "src/lib.rs",
			Links:     []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/lib.rs", DstKind: "note", DstPath: "notes/A.md", UpdatedAt: 10}},
			InputKeys: []string{"a"},
		},
	}))

	// CodeFileHashesByPaths returns only requested paths.
	hashes, err := store.CodeFileHashesByPaths(ctx, []string{"src/app.go", "src/missing.go"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"src/app.go": "hash-go"}, hashes)

	// ApplyNoteMetadataDelta with AffectedLinkKeys enqueues only matching code_link_inputs.
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:            NoteMetadataState{NotesHash: "h1", RawNotesHash: "r1", LoadedAt: 20, Ready: true},
		AffectedLinkKeys: []string{"ALPHA"},
	}))
	pending, err := store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go"}, pending)

	// ClearCodeLinkRescans removes specified paths; empty call does not move write_generation.
	require.NoError(t, store.ClearCodeLinkRescans(ctx, []string{"src/app.go"}))
	pending, err = store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
	genBefore, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.NoError(t, store.ClearCodeLinkRescans(ctx, nil))
	genAfter, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, genBefore, genAfter)

	// ApplyNoteMetadataDelta with FullLinkRebuild + DeletedPaths queues all inputs and removes dangling code doc_links atomically.
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:           NoteMetadataState{NotesHash: "h2", RawNotesHash: "r2", LoadedAt: 30, Ready: true},
		DeletedPaths:    []string{"notes/A.md"},
		FullLinkRebuild: true,
	}))
	pending, err = store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go", "src/lib.rs", "src/other.go"}, pending)
	refsA, err := store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/A.md"})
	require.NoError(t, err)
	require.Empty(t, refsA["notes/A.md"], "deleted note code doc_links must be removed inside ApplyNoteMetadataDelta")

	// SyncNonAnchorCodeRefBatch atomically commits upserts, doc_links, deletes, and clears code_link_rescan only for replaced/deleted paths.
	require.NoError(t, store.SyncNonAnchorCodeRefBatch(ctx,
		[]CodeRefFileRow{
			{Path: "src/lib.rs", Mtime: 100, Size: 10, ContentHash: "h-rs", IndexerVersion: codeanchor.IndexerVersion, UpdatedAt: 30},
			{Path: "src/other.go", Mtime: 200, Size: 20, ContentHash: "h-touch", IndexerVersion: codeanchor.IndexerVersion, UpdatedAt: 30},
		},
		[]codeanchor.DocLinksBatch{{
			SrcPath:   "src/lib.rs",
			Links:     []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/lib.rs", DstKind: "note", DstPath: "notes/B.md", UpdatedAt: 30}},
			InputKeys: []string{"b"},
		}},
		[]string{"src/app.go"},
	))
	// src/app.go (deleted) and src/lib.rs (replaced) cleared; src/other.go (metadata-only upsert) remains queued.
	pending, err = store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/other.go"}, pending)

	byPaths, err := store.CodeRefFilesByPaths(ctx, []string{"src/lib.rs", "src/app.go"})
	require.NoError(t, err)
	require.Len(t, byPaths, 1)
	require.Contains(t, byPaths, "src/lib.rs")
}

func TestIndexedCodeNoteRefsSortingSQLCountsAndClearAllScope(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "code-note-refs-sql.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	metaUnsorted, err := codeanchor.EncodeDocLinkOccurrences([]codeanchor.CodeNoteRefOccurrence{
		{Line: 30, Kind: "wikilink", RawTarget: "Spec", Snippet: "// line 30"},
		{Line: 5, Kind: "wikilink", RawTarget: "Spec", Snippet: "// line 5"},
	})
	require.NoError(t, err)
	require.NoError(t, store.ReplaceDocLinksForPathsBatch(ctx, []codeanchor.DocLinksBatch{
		{
			SrcPath: "src/z.go",
			Links:   []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/z.go", DstKind: "note", DstPath: "docs/Spec.md", Lang: "go", MetaJSON: metaUnsorted, UpdatedAt: 1}},
		},
		{
			SrcPath: "src/a.go",
			Links:   []codeanchor.DocLink{{SrcType: "code", SrcPath: "src/a.go", DstKind: "note", DstPath: "docs/Spec.md", Lang: "go", MetaJSON: `{"refs":[{"line":12},{"line":2}]}`, UpdatedAt: 1}},
		},
	}))
	// Seed malformed, empty-array, non-object, and empty meta_json rows to verify SQL fallback to 1 each.
	for i, badMeta := range []string{"", "{bad", "[1,2]", `{"refs":[]}`} {
		src := "src/bad" + string(rune('0'+i)) + ".go"
		_, err = store.db.ExecContext(ctx, `INSERT INTO doc_links(src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at) VALUES ('code', ?, '', 'note', '', 'docs/Fallback.md', 'go', '', '', ?, 1)`, src, badMeta)
		require.NoError(t, err)
	}

	byNotes, err := store.IndexedCodeNoteRefsForNotes(ctx, []string{"docs/Spec.md"})
	require.NoError(t, err)
	require.Len(t, byNotes["docs/Spec.md"], 4)
	require.Equal(t, "src/a.go", byNotes["docs/Spec.md"][0].CodePath)
	require.Equal(t, 2, byNotes["docs/Spec.md"][0].Line)
	require.Equal(t, "src/a.go", byNotes["docs/Spec.md"][1].CodePath)
	require.Equal(t, 12, byNotes["docs/Spec.md"][1].Line)
	require.Equal(t, "src/z.go", byNotes["docs/Spec.md"][2].CodePath)
	require.Equal(t, 5, byNotes["docs/Spec.md"][2].Line)
	require.Equal(t, "src/z.go", byNotes["docs/Spec.md"][3].CodePath)
	require.Equal(t, 30, byNotes["docs/Spec.md"][3].Line)

	counts, err := store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Equal(t, 4, counts["docs/Spec.md"])
	require.Equal(t, 4, counts["docs/Fallback.md"])

	// ClearAllCodeRefFiles must only delete src_type='code' doc_links, preserving src_type='note'.
	require.NoError(t, store.UpsertCodeRefFilesBatch(ctx, []CodeRefFileRow{
		{Path: "shared/path", Mtime: 1, Size: 1, ContentHash: "h", IndexerVersion: "v1", UpdatedAt: 1},
	}))
	_, err = store.db.ExecContext(ctx, `INSERT INTO doc_links(src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at) VALUES ('note', 'shared/path', '', 'anchor', 'a1', 'src/a.go', '', '', '', '', 1), ('code', 'shared/path', '', 'note', '', 'docs/Spec.md', '', '', '', '', 1)`)
	require.NoError(t, err)
	require.NoError(t, store.ClearAllCodeRefFiles(ctx))
	var noteLinks, codeLinks int
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_links WHERE src_type = 'note' AND src_path = 'shared/path'`).Scan(&noteLinks))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_links WHERE src_type = 'code' AND src_path = 'shared/path'`).Scan(&codeLinks))
	require.Equal(t, 1, noteLinks)
	require.Equal(t, 0, codeLinks)
}
