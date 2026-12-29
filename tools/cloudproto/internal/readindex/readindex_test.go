package readindex

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/mattn/go-sqlite3"
)

func openFreshStoreDB(t *testing.T) (string, *store.Store) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "intel.sqlite")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	return dbPath, st
}

func TestSchemaProofConstantsMatchStore(t *testing.T) {
	ctx := context.Background()
	dbPath, st := openFreshStoreDB(t)

	var stateVersion, proofTarget int
	var proofFingerprint string
	err := st.DB().QueryRowContext(ctx, `
		SELECT s.version, v.target_version, v.schema_fingerprint
		FROM rzm_migration_state s
		JOIN rzm_migration_validation v ON v.domain = s.domain
		WHERE s.domain = 'intel'
	`).Scan(&stateVersion, &proofTarget, &proofFingerprint)
	if err != nil {
		_ = st.Close()
		t.Fatalf("query intel migration proof: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	if IntelSchemaVersion != stateVersion || IntelSchemaVersion != proofTarget {
		t.Fatalf("IntelSchemaVersion=%d does not match store state=%d target=%d", IntelSchemaVersion, stateVersion, proofTarget)
	}
	if IntelSchemaFingerprint != proofFingerprint {
		t.Fatalf("IntelSchemaFingerprint=%q does not match store %q", IntelSchemaFingerprint, proofFingerprint)
	}

	idx, err := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		t.Fatalf("OpenReadOnlyExisting fresh store DB: %v", err)
	}
	defer func() { _ = idx.Close() }()

	if _, err := idx.DB().ExecContext(ctx, `INSERT INTO index_metadata(key, value) VALUES ('ro_probe', 'fail')`); err == nil {
		t.Fatal("expected read-only handle to reject write")
	}

	var nilIdx *Index
	if nilIdx.DB() != nil {
		t.Fatal("expected nil DB on nil Index")
	}
	if err := nilIdx.Close(); err != nil {
		t.Fatalf("nil Index.Close(): %v", err)
	}
}

func TestOpenReadOnlyExistingDifferentialVsStore(t *testing.T) {
	ctx := context.Background()

	classifyErr := func(err error) string {
		if err == nil {
			return "nil"
		}
		var future *migration.ErrFutureSchema
		if errors.As(err, &future) {
			return "future"
		}
		var drift *migration.ErrSchemaDrift
		if errors.As(err, &drift) {
			return "drift"
		}
		if errors.Is(err, os.ErrNotExist) {
			return "not_exist"
		}
		if errors.Is(err, context.Canceled) {
			return "canceled"
		}
		return "other"
	}

	t.Run("basic argument and context guards", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}

		cancelled, cancel := context.WithCancel(ctx)
		cancel()

		missingPath := filepath.Join(t.TempDir(), "missing.sqlite")
		cases := []struct {
			name string
			path string
			ctx  context.Context
		}{
			{"empty path", "", ctx},
			{"missing file", missingPath, ctx},
			{"canceled context", dbPath, cancelled},
			{"nil context on valid db", dbPath, nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				pool := sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1}
				wantSt, wantErr := store.OpenReadOnlyExisting(tc.path, tc.ctx, pool)
				if wantSt != nil {
					_ = wantSt.Close()
				}
				gotIdx, gotErr := OpenReadOnlyExisting(tc.path, tc.ctx, pool)
				if gotIdx != nil {
					_ = gotIdx.Close()
				}
				if classifyErr(gotErr) != classifyErr(wantErr) {
					t.Fatalf("error class mismatch: readindex=%v (%s) store=%v (%s)", gotErr, classifyErr(gotErr), wantErr, classifyErr(wantErr))
				}
			})
		}
	})

	mutations := []struct {
		name  string
		stmts []string
	}{
		{
			name:  "valid current db",
			stmts: nil,
		},
		{
			name:  "missing proof row",
			stmts: []string{`DELETE FROM rzm_migration_validation WHERE domain = 'intel'`},
		},
		{
			name:  "missing proof table",
			stmts: []string{`DROP TABLE rzm_migration_validation`},
		},
		{
			name:  "mismatched sqlite_schema_version",
			stmts: []string{`UPDATE rzm_migration_validation SET sqlite_schema_version = -1 WHERE domain = 'intel'`},
		},
		{
			name:  "mismatched schema_fingerprint",
			stmts: []string{`UPDATE rzm_migration_validation SET schema_fingerprint = 'stale-fingerprint' WHERE domain = 'intel'`},
		},
		{
			name:  "dirty migration state",
			stmts: []string{`UPDATE rzm_migration_state SET dirty = 1 WHERE domain = 'intel'`},
		},
		{
			name:  "older schema version",
			stmts: []string{`UPDATE rzm_migration_state SET version = version - 1 WHERE domain = 'intel'`},
		},
		{
			name:  "future schema version",
			stmts: []string{`UPDATE rzm_migration_state SET version = 999999 WHERE domain = 'intel'`},
		},
	}

	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			dbPath, st := openFreshStoreDB(t)
			for _, stmt := range tc.stmts {
				if _, err := st.DB().ExecContext(ctx, stmt); err != nil {
					_ = st.Close()
					t.Fatalf("exec %q: %v", stmt, err)
				}
			}
			if err := st.Close(); err != nil {
				t.Fatalf("close store: %v", err)
			}

			pool := sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1}
			wantSt, wantErr := store.OpenReadOnlyExisting(dbPath, ctx, pool)
			if wantSt != nil {
				_ = wantSt.Close()
			}
			gotIdx, gotErr := OpenReadOnlyExisting(dbPath, ctx, pool)
			if gotIdx != nil {
				_ = gotIdx.Close()
			}

			if classifyErr(gotErr) != classifyErr(wantErr) {
				t.Fatalf("error class mismatch: readindex=%v (%s) store=%v (%s)", gotErr, classifyErr(gotErr), wantErr, classifyErr(wantErr))
			}
			var wantFuture, gotFuture *migration.ErrFutureSchema
			if errors.As(wantErr, &wantFuture) {
				if !errors.As(gotErr, &gotFuture) {
					t.Fatalf("expected ErrFutureSchema, got %v", gotErr)
				}
				if *gotFuture != *wantFuture {
					t.Fatalf("ErrFutureSchema mismatch: got %+v want %+v", *gotFuture, *wantFuture)
				}
			}
		})
	}

	t.Run("corrupt pages hit by schema proof read", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		if err := st.Checkpoint(ctx, true); err != nil {
			_ = st.Close()
			t.Fatalf("checkpoint: %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatalf("read db: %v", err)
		}
		for off := 4096; off < len(raw); off += 4096 {
			for j := 0; j < 64 && off+j < len(raw); j++ {
				raw[off+j] ^= 0xaa
			}
		}
		if err := os.WriteFile(dbPath, raw, 0o600); err != nil {
			t.Fatalf("write corrupt db: %v", err)
		}

		pool := sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1}
		wantSt, wantErr := store.OpenReadOnlyExisting(dbPath, ctx, pool)
		if wantSt != nil {
			_ = wantSt.Close()
		}
		gotIdx, gotErr := OpenReadOnlyExisting(dbPath, ctx, pool)
		if gotIdx != nil {
			_ = gotIdx.Close()
		}
		if wantErr == nil || gotErr == nil {
			t.Fatalf("expected both opens to fail on corrupt db: readindex=%v store=%v", gotErr, wantErr)
		}
		if classifyErr(gotErr) != classifyErr(wantErr) {
			t.Fatalf("corrupt error class mismatch: readindex=%v (%s) store=%v (%s)", gotErr, classifyErr(gotErr), wantErr, classifyErr(wantErr))
		}
		if !sqliteutil.IsCorruptError(gotErr) || !sqliteutil.IsCorruptError(wantErr) {
			t.Fatalf("expected corrupt error from both: readindex=%v store=%v", gotErr, wantErr)
		}
	})

	t.Run("operational proof read error is not schema drift", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		idx, err := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
		if err != nil {
			t.Fatalf("OpenReadOnlyExisting: %v", err)
		}
		defer func() { _ = idx.Close() }()

		conn, err := idx.DB().Conn(ctx)
		if err != nil {
			t.Fatalf("acquire conn: %v", err)
		}
		denied := false
		if err := conn.Raw(func(raw any) error {
			raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(func(op int, table, column, database string) int {
				if op == sqlite3.SQLITE_READ && table == "rzm_migration_validation" {
					denied = true
					return sqlite3.SQLITE_DENY
				}
				return sqlite3.SQLITE_OK
			})
			return nil
		}); err != nil {
			_ = conn.Close()
			t.Fatalf("register authorizer: %v", err)
		}
		if err := conn.Close(); err != nil {
			t.Fatalf("release conn: %v", err)
		}

		valErr := idx.validateExistingSchema(ctx)
		if !denied {
			t.Fatal("authorizer fault did not reach schema proof query")
		}
		var drift *migration.ErrSchemaDrift
		if errors.As(valErr, &drift) {
			t.Fatalf("operational read failure must not wrap as ErrSchemaDrift: %v", valErr)
		}
		var sqliteErr sqlite3.Error
		if !errors.As(valErr, &sqliteErr) || sqliteErr.Code != sqlite3.ErrAuth {
			t.Fatalf("expected sqlite3.ErrAuth, got %v", valErr)
		}
	})
}

func TestCheckIntegrityDifferentialVsStore(t *testing.T) {
	ctx := context.Background()
	dbPath, st := openFreshStoreDB(t)
	if _, err := st.DB().ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body)
		VALUES ('doc_section', 'sec-1', 'notes/a.md', 'Title', 'searchable body text')
	`); err != nil {
		_ = st.Close()
		t.Fatalf("seed intel_fts: %v", err)
	}
	if err := st.Checkpoint(ctx, true); err != nil {
		_ = st.Close()
		t.Fatalf("checkpoint: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	pool := sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1}
	t.Run("healthy", func(t *testing.T) {
		roStore, err := store.OpenReadOnlyExisting(dbPath, ctx, pool)
		if err != nil {
			t.Fatalf("store.OpenReadOnlyExisting: %v", err)
		}
		defer func() { _ = roStore.Close() }()
		roIdx, err := OpenReadOnlyExisting(dbPath, ctx, pool)
		if err != nil {
			t.Fatalf("readindex.OpenReadOnlyExisting: %v", err)
		}
		defer func() { _ = roIdx.Close() }()

		if err := roStore.CheckIntegrity(ctx); err != nil {
			t.Fatalf("store.CheckIntegrity healthy: %v", err)
		}
		if err := roIdx.CheckIntegrity(ctx); err != nil {
			t.Fatalf("readindex.CheckIntegrity healthy: %v", err)
		}
	})

	t.Run("corrupt FTS5 shadow content", func(t *testing.T) {
		// Deleting intel_fts_content keeps PRAGMA schema_version intact so both
		// OpenReadOnlyExisting calls succeed and CheckIntegrity catches corruption.
		ftsCorruptPath, ftsStore := openFreshStoreDB(t)
		if _, err := ftsStore.DB().ExecContext(ctx, `
			INSERT INTO intel_fts(item_type, item_id, path, title, body)
			VALUES ('doc_section', 'sec-1', 'notes/a.md', 'Title', 'searchable body text')
		`); err != nil {
			_ = ftsStore.Close()
			t.Fatalf("seed fts corrupt db: %v", err)
		}
		if _, err := ftsStore.DB().ExecContext(ctx, `DELETE FROM intel_fts_content`); err != nil {
			_ = ftsStore.Close()
			t.Fatalf("corrupt intel_fts_content: %v", err)
		}
		if err := ftsStore.Close(); err != nil {
			t.Fatalf("close fts corrupt store: %v", err)
		}
		ftsRoStore, err := store.OpenReadOnlyExisting(ftsCorruptPath, ctx, pool)
		if err != nil {
			t.Fatalf("store.OpenReadOnlyExisting fts corrupt: %v", err)
		}
		defer func() { _ = ftsRoStore.Close() }()
		ftsRoIdx, err := OpenReadOnlyExisting(ftsCorruptPath, ctx, pool)
		if err != nil {
			t.Fatalf("readindex.OpenReadOnlyExisting fts corrupt: %v", err)
		}
		defer func() { _ = ftsRoIdx.Close() }()
		wantFTSErr := ftsRoStore.CheckIntegrity(ctx)
		gotFTSErr := ftsRoIdx.CheckIntegrity(ctx)
		if !sqliteutil.IsCorruptError(wantFTSErr) || !sqliteutil.IsCorruptError(gotFTSErr) {
			t.Fatalf("expected FTS corruption error from both: readindex=%v store=%v", gotFTSErr, wantFTSErr)
		}
	})

	t.Run("corrupt database page", func(t *testing.T) {
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatalf("read db: %v", err)
		}
		// Corrupt a data page, not a schema page (the last page can belong to
		// sqlite_schema), so the open succeeds and CheckIntegrity sees the damage.
		probe, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ReadOnly: true}), pool)
		if err != nil {
			t.Fatalf("open probe db: %v", err)
		}
		var rootPage int
		err = probe.QueryRowContext(ctx, `SELECT rootpage FROM sqlite_master WHERE name = 'intel_fts_content'`).Scan(&rootPage)
		_ = probe.Close()
		if err != nil {
			t.Fatalf("read intel_fts_content root page: %v", err)
		}
		dataPage := (rootPage - 1) * 4096
		if rootPage < 2 || dataPage+4096 > len(raw) {
			t.Fatalf("unexpected root page %d for db size %d", rootPage, len(raw))
		}
		for j := 0; j < 256; j++ {
			raw[dataPage+j] ^= 0xff
		}
		if err := os.WriteFile(dbPath, raw, 0o600); err != nil {
			t.Fatalf("write corrupt db: %v", err)
		}

		corruptDB, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ReadOnly: true}), pool)
		if err != nil {
			t.Fatalf("open corrupt db: %v", err)
		}
		defer func() { _ = corruptDB.Close() }()

		gotErr := (&Index{db: corruptDB}).CheckIntegrity(ctx)
		wantErr := sqliteutil.QuickIntegrityCheck(ctx, corruptDB)
		if !sqliteutil.IsCorruptError(gotErr) || !sqliteutil.IsCorruptError(wantErr) {
			t.Fatalf("expected corruption errors, got readindex=%v quick=%v", gotErr, wantErr)
		}
	})
}

func TestNoteMetadataDifferentialVsStore(t *testing.T) {
	ctx := context.Background()

	compareMetadata := func(t *testing.T, dbPath string) {
		t.Helper()
		pool := sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1}
		roStore, err := store.OpenReadOnlyExisting(dbPath, ctx, pool)
		if err != nil {
			t.Fatalf("store.OpenReadOnlyExisting: %v", err)
		}
		defer func() { _ = roStore.Close() }()
		roIdx, err := OpenReadOnlyExisting(dbPath, ctx, pool)
		if err != nil {
			t.Fatalf("readindex.OpenReadOnlyExisting: %v", err)
		}
		defer func() { _ = roIdx.Close() }()

		wantState, wantStateErr := roStore.GetNoteMetadataState(ctx)
		gotState, gotStateErr := roIdx.GetNoteMetadataState(ctx)
		if (gotStateErr != nil) != (wantStateErr != nil) {
			t.Fatalf("GetNoteMetadataState err mismatch: got=%v want=%v", gotStateErr, wantStateErr)
		}
		if gotState.NotesHash != wantState.NotesHash ||
			gotState.RawNotesHash != wantState.RawNotesHash ||
			gotState.LoadedAt != wantState.LoadedAt ||
			gotState.Ready != wantState.Ready {
			t.Fatalf("GetNoteMetadataState mismatch: got=%+v want=%+v", gotState, wantState)
		}

		wantRows, wantRowsErr := roStore.CurrentNoteMetadataRows(ctx)
		gotRows, gotRowsErr := roIdx.CurrentNoteMetadataRows(ctx)
		if (gotRowsErr != nil) != (wantRowsErr != nil) {
			t.Fatalf("CurrentNoteMetadataRows err mismatch: got=%v want=%v", gotRowsErr, wantRowsErr)
		}
		if len(gotRows) != len(wantRows) {
			t.Fatalf("CurrentNoteMetadataRows count mismatch: got=%d want=%d", len(gotRows), len(wantRows))
		}
		for i := range wantRows {
			w := wantRows[i]
			g := gotRows[i]
			wantConverted := NoteMetadataRow{
				NoteID:         w.NoteID,
				Path:           w.Path,
				Title:          w.Title,
				ContentHash:    w.ContentHash,
				IndexerVersion: w.IndexerVersion,
				Mtime:          w.Mtime,
				Size:           w.Size,
				IndexedAt:      w.IndexedAt,
				FormatID:       w.FormatID,
				Projection: NoteProjectionState{
					ProviderVersion:   w.Projection.ProviderVersion,
					ProjectionVersion: w.Projection.ProjectionVersion,
					SourceContentHash: w.Projection.SourceContentHash,
					Status:            NoteProjectionStatus(w.Projection.Status),
					DiagnosticCode:    w.Projection.DiagnosticCode,
					DiagnosticDetail:  w.Projection.DiagnosticDetail,
					UpdatedAt:         w.Projection.UpdatedAt,
				},
			}
			if !reflect.DeepEqual(g, wantConverted) {
				t.Fatalf("row %d mismatch:\ngot:  %+v\nwant: %+v", i, g, wantConverted)
			}
		}
	}

	t.Run("empty metadata state", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		compareMetadata(t, dbPath)
	})

	t.Run("unready metadata state", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		if _, err := st.DB().ExecContext(ctx, `
			INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready)
			VALUES ('h1', 'r1', 100, 0)
		`); err != nil {
			_ = st.Close()
			t.Fatalf("insert metadata state: %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		compareMetadata(t, dbPath)
	})

	t.Run("ready zero loaded_at", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		if _, err := st.DB().ExecContext(ctx, `
			INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready)
			VALUES ('h1', 'r1', 0, 1)
		`); err != nil {
			_ = st.Close()
			t.Fatalf("insert metadata state: %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		compareMetadata(t, dbPath)
	})

	t.Run("mixed current stale fatal unindexed and missing projection", func(t *testing.T) {
		dbPath, st := openFreshStoreDB(t)
		stmts := []string{
			`INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready) VALUES ('old', 'rold', 10, 0)`,
			`INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready) VALUES ('new', 'rnew', 20, 1)`,
			`INSERT INTO notes(id, path, title, content_hash, indexer_version, mtime, size, indexed_at, format_id) VALUES (1, 'notes/current.md', 'Current', 'sha-cur', 'v1', 100, 42, 20, 'markdown')`,
			`INSERT INTO note_projection_state(note_id, provider_version, projection_version, source_content_hash, status, diagnostic_code, diagnostic_detail, updated_at) VALUES (1, 'md-v1', 'p-v1', 'sha-cur', 'current', '', '', 20)`,
			`INSERT INTO notes(id, path, title, content_hash, indexer_version, mtime, size, indexed_at, format_id) VALUES (2, 'notes/stale.md', 'Stale', 'sha-stale', 'v1', 101, 17, 20, 'markdown')`,
			`INSERT INTO note_projection_state(note_id, provider_version, projection_version, source_content_hash, status, diagnostic_code, diagnostic_detail, updated_at) VALUES (2, 'md-v1', 'p-v1', 'sha-old', 'stale', '', '', 19)`,
			`INSERT INTO notes(id, path, title, content_hash, indexer_version, mtime, size, indexed_at, format_id) VALUES (3, 'notes/fatal.html', 'Fatal', 'sha-fatal', 'v1', 102, 99, 20, 'html')`,
			`INSERT INTO note_projection_state(note_id, provider_version, projection_version, source_content_hash, status, diagnostic_code, diagnostic_detail, updated_at) VALUES (3, 'html-v1', 'p-v1', 'sha-fatal', 'fatal', 'parse_error', 'bad html', 20)`,
			`INSERT INTO notes(id, path, title, content_hash, indexer_version, mtime, size, indexed_at, format_id) VALUES (4, 'notes/no-proj.md', '', 'sha-noproj', '', 103, 5, 20, 'markdown')`,
			`INSERT INTO notes(id, path, title, content_hash, indexer_version, mtime, size, indexed_at, format_id) VALUES (5, 'notes/unindexed.md', 'Unindexed', '', '', 0, 0, 0, 'markdown')`,
		}
		for _, stmt := range stmts {
			if _, err := st.DB().ExecContext(ctx, stmt); err != nil {
				_ = st.Close()
				t.Fatalf("exec %q: %v", stmt, err)
			}
		}
		if err := st.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		compareMetadata(t, dbPath)
	})
}

func TestSearchNoteFTSDifferentialVsStore(t *testing.T) {
	ctx := context.Background()
	dbPath, st := openFreshStoreDB(t)

	stmts := []string{
		`INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
		 VALUES ('sec-alpha-1', 'notes/alpha.md', 'Alpha Section Override', 1, 0, 50, 'quantum architecture primary body', 'fp1', 1)`,
		`INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
		 VALUES ('sec-alpha-2', 'notes/alpha.md', 'Tie Title', 2, 51, 90, 'tiebreaktoken repeated content', 'fp2', 1)`,
		`INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
		 VALUES ('sec-beta-1', 'notes/beta.md', 'Tie Title', 1, 0, 40, 'tiebreaktoken repeated content', 'fp3', 1)`,
		`INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
		 VALUES ('sec-unicode', 'notes/unicode.md', '日本語', 1, 0, 40, '東京タワー architecture note', 'fp4', 1)`,
		`INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, fqn, start_byte, end_byte, start_line, end_line, fingerprint, updated_at)
		 VALUES ('anc-1', 'go', 'func', 'pkg/foo.go', 'QuantumFunc', 'pkg.QuantumFunc', 0, 20, 1, 3, 'fp-anc', 1)`,
		`INSERT INTO ontology_nodes(node_id, note_path, node_ref_json, node_kind, title, start_byte, end_byte, updated_at)
		 VALUES ('ont-1', 'notes/ont.md', '{"id":"ont-1"}', 'record', 'Ontology Record', 0, 10, 1)`,

		`INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES
		 ('doc_section', 'sec-alpha-1', 'notes/alpha.md', 'Alpha Raw Title', 'quantum architecture primary body'),
		 ('doc_section', 'sec-alpha-2', 'notes/alpha.md', 'Tie Title', 'tiebreaktoken repeated content'),
		 ('doc_section', 'sec-beta-1', 'notes/beta.md', 'Tie Title', 'tiebreaktoken repeated content'),
		 ('doc_section', 'sec-unicode', 'notes/unicode.md', '日本語', '東京タワー architecture note'),
		 ('note_region_visible', 'reg-vis-1', 'notes/regions.md', 'Region Visible', 'regionmatch shared phrasing'),
		 ('note_region_supplemental', 'reg-sup-1', 'notes/regions-sup.md', 'Region Supplemental', 'regionmatch shared phrasing'),
		 ('ontology_record', 'ont-1', 'notes/ont.md', 'Ontology Record', 'ontologyterm embedded record'),
		 ('doc_section', 'sec-phase-path', 'notes/phase.md', 'Budget', 'needs 2 people'),
		 ('doc_section', 'sec-phase-2', 'notes/phase-2.md', 'Phase 2 Rollout', 'delivery rollout'),
		 ('anchor', 'anc-1', 'pkg/foo.go', 'QuantumFunc', 'quantum codeonlytoken anchor body')`,
	}
	for _, stmt := range stmts {
		if _, err := st.DB().ExecContext(ctx, stmt); err != nil {
			_ = st.Close()
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	pool := sqliteutil.Options{MaxOpenConns: 2, MaxIdleConns: 2}
	roStore, err := store.OpenReadOnlyExisting(dbPath, ctx, pool)
	if err != nil {
		t.Fatalf("store.OpenReadOnlyExisting: %v", err)
	}
	defer func() { _ = roStore.Close() }()
	roIdx, err := OpenReadOnlyExisting(dbPath, ctx, pool)
	if err != nil {
		t.Fatalf("readindex.OpenReadOnlyExisting: %v", err)
	}
	defer func() { _ = roIdx.Close() }()

	queries := []struct {
		name  string
		query string
		limit int
	}{
		{"empty", "", 10},
		{"whitespace", "   \t\n", 10},
		{"punctuation only", "!!!", 10},
		{"fts operators", `NOT * "unterminated NEAR/5 ()`, 10},
		{"single token excludes code anchor", "quantum", 10},
		{"code-only token returns zero note hits", "codeonlytoken", 10},
		{"supplemental downranking", "regionmatch", 10},
		{"ontology record included", "ontologyterm", 10},
		{"unicode query", "東京タワー", 10},
		{"sentence with stopwords", "the quick brown fox in quantum architecture", 10},
		{"tie break order", "tiebreaktoken", 10},
		{"default limit when non-positive", "architecture", 0},
		{"tight limit", "architecture", 1},
		{"distinguishing digit gates path-only rows", "phase 2", 10},
	}

	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			wantRows, wantErr := roStore.SearchIntelFTSFiltered(ctx, tc.query, tc.limit, store.IntelSearchFilters{Types: []string{"note"}})
			gotRows, gotErr := roIdx.SearchNoteFTS(ctx, tc.query, tc.limit)
			if (gotErr != nil) != (wantErr != nil) {
				t.Fatalf("error mismatch for %q: readindex=%v store=%v", tc.query, gotErr, wantErr)
			}
			if wantErr != nil {
				return
			}
			if len(gotRows) != len(wantRows) {
				t.Fatalf("hit count mismatch for %q: got=%d want=%d\ngot=%+v\nwant=%+v", tc.query, len(gotRows), len(wantRows), gotRows, wantRows)
			}
			for i := range wantRows {
				w := wantRows[i]
				g := gotRows[i]
				if g.Type != w.Type || g.ID != w.ID || g.Path != w.Path || g.Title != w.Title || math.Abs(g.Score-w.Score) > 1e-12 {
					t.Fatalf("row %d mismatch for %q:\ngot:  %+v\nwant: {Type:%s ID:%s Path:%s Title:%s Score:%v}",
						i, tc.query, g, w.Type, w.ID, w.Path, w.Title, w.Score)
				}
			}
		})
	}

	t.Run("supplemental ranks below visible", func(t *testing.T) {
		regionRows, err := roIdx.SearchNoteFTS(ctx, "regionmatch", 10)
		if err != nil || len(regionRows) != 2 {
			t.Fatalf("regionmatch: err=%v rows=%+v", err, regionRows)
		}
		if regionRows[0].Type != "note_region_visible" || regionRows[1].Type != "note_region_supplemental" {
			t.Fatalf("expected visible region before supplemental, got %+v", regionRows)
		}
	})

	t.Run("missing intel tables returns error", func(t *testing.T) {
		brokenPath := filepath.Join(t.TempDir(), "broken.sqlite")
		brokenDB, err := sqliteutil.OpenDSN(sqliteutil.DSN(brokenPath), sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
		if err != nil {
			t.Fatalf("open broken db: %v", err)
		}
		defer func() { _ = brokenDB.Close() }()
		if _, err := (&Index{db: brokenDB}).SearchNoteFTS(ctx, "quantum", 10); err == nil {
			t.Fatal("expected error when intel tables are missing")
		}
	})
}
