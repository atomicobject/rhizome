package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/stretchr/testify/require"
)

func TestSchemaV84ToV85UpgradePreservesProofAndDetectsDrift(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade-v84-v85.sqlite")

	v84, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 84)
	require.NoError(t, err)

	// Confirm v84 does not yet carry v85 checkpoint tables or updated trigger SQL.
	hasCheckpoint, err := v84.tableExists(ctx, "ontology_readiness_checkpoint")
	require.NoError(t, err)
	require.False(t, hasCheckpoint)
	hasPending, err := v84.tableExists(ctx, "ontology_readiness_pending")
	require.NoError(t, err)
	require.False(t, hasPending)
	var v84TriggerSQL string
	require.NoError(t, v84.db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'ontology_readiness_notes_UPDATE'`).Scan(&v84TriggerSQL))
	require.NotContains(t, v84TriggerSQL, "ontology_readiness_checkpoint")

	// Seed a live readiness proof under v84 (as written by a v84 binary).
	metadata := NoteMetadataState{NotesHash: "notes-v84", RawNotesHash: "raw-v84", LoadedAt: 10, Ready: true}
	require.NoError(t, v84.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: metadata,
		Notes: []NoteMetadataRow{{
			Path: "note.md", Title: "Source", ContentHash: "source-v1", FormatID: "markdown",
			Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "provider-v1", ProjectionVersion: "projection-v1", SourceContentHash: "source-v1", UpdatedAt: 10},
		}},
	}))
	state := OntologySchemaState{SchemaHash: "schema-v1", NotesHash: metadata.NotesHash, MaterializationVersion: 1, LoadedAt: 10, Ready: true, ErrorJSON: "[]"}
	_, err = v84.db.ExecContext(ctx, `
		INSERT INTO ontology_schema_state (schema_hash, notes_hash, materialization_version, loaded_at, ready, error_json)
		VALUES (?, ?, ?, ?, 1, ?)
	`, state.SchemaHash, state.NotesHash, state.MaterializationVersion, state.LoadedAt, state.ErrorJSON)
	require.NoError(t, err)
	require.NoError(t, v84.ApplyOntologyDelta(ctx, OntologyDelta{
		Assessments: []OntologyNoteAssessmentRow{{NotePath: "note.md", DeclaredType: "Spec", ResolvedType: "Spec", AssessmentJSON: `{"notePath":"note.md"}`, SchemaHash: "schema-v1", UpdatedAt: 10}},
		NoteStates:  []OntologyNoteStateRow{{NotePath: "note.md", InputFingerprint: "input-v1", SchemaHash: "schema-v1", ResolvedType: "Spec", UpdatedAt: 10}},
		NoteTypes:   []OntologyNoteTypeRow{{NotePath: "note.md", TypeName: "Spec", SchemaHash: "schema-v1", UpdatedAt: 10}},
		ReadModels: []readmodel.NodeReadModel{{
			NotePaths: []string{"note.md"},
			Nodes:     []readmodel.NodeRow{{NodeID: "node:source", NotePath: "note.md", NodeRefJSON: "{}", NodeKind: "NOTE", TypeName: "Spec", SchemaHash: "schema-v1", UpdatedAt: 10}},
		}},
	}))
	_, err = v84.db.ExecContext(ctx, `
		INSERT INTO ontology_readiness (
			id, schema_hash, notes_hash, raw_notes_hash, metadata_loaded_at,
			materialization_version, ontology_loaded_at, provider_hash, error_json
		) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
	`, state.SchemaHash, metadata.NotesHash, metadata.RawNotesHash, metadata.LoadedAt,
		state.MaterializationVersion, state.LoadedAt, "provider-witness-v1", state.ErrorJSON)
	require.NoError(t, err)
	readyBefore, err := v84.GetOntologyReadiness(ctx, "provider-witness-v1")
	require.NoError(t, err)
	require.True(t, readyBefore.Ready)
	require.NoError(t, v84.Close())

	// Upgrade v84 -> v85.
	upgraded, err := Open(dbPath)
	require.NoError(t, err)

	var version int
	require.NoError(t, upgraded.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, currentSchemaVersion, version)
	var fingerprint string
	require.NoError(t, upgraded.db.QueryRowContext(ctx, `SELECT schema_fingerprint FROM rzm_migration_validation WHERE domain = 'intel'`).Scan(&fingerprint))
	require.Equal(t, currentIntelSchemaFingerprint, fingerprint)

	hasCheckpoint, err = upgraded.tableExists(ctx, "ontology_readiness_checkpoint")
	require.NoError(t, err)
	require.True(t, hasCheckpoint)
	hasPending, err = upgraded.tableExists(ctx, "ontology_readiness_pending")
	require.NoError(t, err)
	require.True(t, hasPending)

	// Existing live readiness proof survives the v84 -> v85 migration intact.
	readyAfter, err := upgraded.GetOntologyReadiness(ctx, "provider-witness-v1")
	require.NoError(t, err)
	require.True(t, readyAfter.Ready)

	// Migration step is idempotent and preserves the live proof.
	require.NoError(t, upgraded.withWriteTx(ctx, func(tx *sql.Tx) error {
		return migrateOntologyReadinessCheckpointSchema(ctx, tx)
	}))
	readyAfterIdempotent, err := upgraded.GetOntologyReadiness(ctx, "provider-witness-v1")
	require.NoError(t, err)
	require.True(t, readyAfterIdempotent.Ready)

	// Downgrading one trigger to v76/v84 SQL triggers typed ErrSchemaDrift.
	_, err = upgraded.db.ExecContext(ctx, `DROP TRIGGER ontology_readiness_notes_UPDATE; `+ontologyReadinessV76TriggerSQL("notes", "UPDATE"))
	require.NoError(t, err)
	err = upgraded.ensureSchemaVersion(ctx, currentSchemaVersion)
	var drift *migration.ErrSchemaDrift
	require.ErrorAs(t, err, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)
	require.NoError(t, upgraded.Close())

	// Read-only open also rejects the drifted v85 database.
	ro, roErr := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{})
	if ro != nil {
		_ = ro.Close()
	}
	drift = nil
	require.ErrorAs(t, roErr, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)

	// Recovery open rebuilds cleanly, and ResetDomain recreates v85 schema.
	recovered, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = recovered.Close() })
	require.NoError(t, recovered.ResetDomain(ctx))
	require.NoError(t, recovered.ensureSchemaWithRecovery(ctx, currentSchemaVersion))
	hasCheckpoint, err = recovered.tableExists(ctx, "ontology_readiness_checkpoint")
	require.NoError(t, err)
	require.True(t, hasCheckpoint)
}

func TestOntologyReadinessCheckpointDirectSQLMutationInvalidatesAll60Triggers(t *testing.T) {
	ctx := context.Background()
	store, delta := readinessFixture(t)
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))

	// Seed an active checkpoint + pending row so every trigger must clear all three tables.
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		cp, err := captureReadinessCheckpointTx(ctx, tx)
		if err != nil {
			return err
		}
		if err := recordPendingPriorStateTx(ctx, tx, &cp, []string{"note.md"}); err != nil {
			return err
		}
		return writeOntologyReadinessCheckpointTx(ctx, tx, cp)
	}))

	var checkpoint, pending int
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM ontology_readiness_checkpoint),
		(SELECT COUNT(*) FROM ontology_readiness_pending)`).Scan(&checkpoint, &pending))
	require.Equal(t, 1, checkpoint)
	require.Equal(t, 1, pending)
	requireDirectSQLInvalidatesReadiness(t, ctx, store)
}

func requireDirectSQLInvalidatesReadiness(t *testing.T, ctx context.Context, store *Store) {
	t.Helper()
	requireReadiness(t, store, true)
	columns := map[string]string{
		"notes": "title", "note_metadata_state": "notes_hash", "note_projection_state": "provider_version",
		"note_projection_payloads": "payload_json", "property_keys": "property_name", "note_property_values": "value_text",
		"note_tags": "tag_norm", "note_link_inputs": "lookup_key", "note_fragment_targets": "target_text",
		"note_projection_diagnostics": "message", "graph_doc_edges": "kind", "ontology_schema_state": "schema_hash",
		"ontology_note_assessments": "assessment_json", "ontology_note_state": "input_fingerprint",
		"ontology_note_types": "type_name", "ontology_edges": "relation_name", "ontology_type_policies": "policy_json",
		"ontology_nodes": "title", "ontology_node_field_values": "value_text", "ontology_node_field_value_dependencies": "target_input",
	}
	require.Len(t, columns, len(ontologyReadinessSourceTables))

	for table, column := range columns {
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			t.Run(table+"/"+event, func(t *testing.T) {
				tx, err := store.db.BeginTx(ctx, nil)
				require.NoError(t, err)
				defer func() { _ = tx.Rollback() }()
				query := fmt.Sprintf("UPDATE %s SET %s = %s", table, column, column)
				if event == "INSERT" {
					query = fmt.Sprintf("INSERT OR REPLACE INTO %s SELECT * FROM %s", table, table)
				} else if event == "DELETE" {
					query = "DELETE FROM " + table
				}
				result, err := tx.ExecContext(ctx, query)
				require.NoError(t, err)
				changed, err := result.RowsAffected()
				require.NoError(t, err)
				require.Positive(t, changed)

				var proofs, checkpoints, pending int
				require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_readiness`).Scan(&proofs))
				require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_readiness_checkpoint`).Scan(&checkpoints))
				require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_readiness_pending`).Scan(&pending))
				require.Zero(t, proofs)
				require.Zero(t, checkpoints)
				require.Zero(t, pending)
			})
		}
	}
	requireReadiness(t, store, true)
}

func TestCheckpointActiveOnlyHelpersNeverPromoteLiveReadiness(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		call       func(s *Store) error
		keepsProof bool
	}{
		{
			name: "UpsertNotesWithCleanupBatch",
			call: func(s *Store) error {
				_, err := s.UpsertNotesWithCleanupBatch(ctx, []codeanchor.NoteWithKeepLabels{
					{Note: codeanchor.Note{Path: "extra.md", Title: "Extra"}},
				})
				return err
			},
		},
		{
			name: "UpsertNoteMetadataBatch",
			call: func(s *Store) error {
				return s.UpsertNoteMetadataBatch(ctx, map[string]codeanchor.NoteIndexMeta{
					"note.md": {ContentHash: "changed-hash", IndexerVersion: "v-test", Mtime: 99},
				})
			},
		},
		{
			name: "StampNoteIndexerVersion",
			call: func(s *Store) error {
				return s.StampNoteIndexerVersion(ctx, []string{"note.md"}, "v-stamped")
			},
			keepsProof: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, delta := readinessFixture(t)
			require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
			requireReadiness(t, store, true)

			require.NoError(t, tc.call(store))
			requireReadiness(t, store, tc.keepsProof)
			// GetOntologyReadinessCheckpoint also accepts a live proof.
			// Check the stored row to detect an unintended promotion.
			requireNoCheckpointRow(t, store)

			// Re-establish readiness, then start a tracked scoped transition
			// that creates an active checkpoint; helper must preserve it and
			// record its touched path in pending.
			store2, delta2 := readinessFixture(t)
			require.NoError(t, store2.ApplyOntologyDelta(ctx, delta2))
			_, err := store2.ApplyOwnershipTransitions(ctx, []OwnershipTransition{{
				Path:   "note.md",
				Target: OwnershipTargetNote,
				Note: &NoteSourceState{
					Title:             "Source",
					FormatID:          "markdown",
					ContentHash:       "source-v2",
					ProviderVersion:   "provider-v1",
					ProjectionVersion: "projection-v1",
					Status:            NoteProjectionStatusCurrent,
					ObservedAt:        20,
				},
				RefreshInPlace: true,
			}})
			require.NoError(t, err)
			cpBefore, err := store2.GetOntologyReadinessCheckpoint(ctx, "provider-witness-v1")
			require.NoError(t, err)
			require.True(t, cpBefore.Valid)

			require.NoError(t, tc.call(store2))
			cpAfter, err := store2.GetOntologyReadinessCheckpoint(ctx, "provider-witness-v1")
			require.NoError(t, err)
			require.True(t, cpAfter.Valid, "active checkpoint must survive in-flight structural helper")
		})
	}
}

// A live runtime stamps indexer_version and replays anchor metadata after it
// has published a note edit, and may do so after it told a reader the
// projection is current. Those writes change no ontology input, so they must
// keep the proof; any write that does change an input still clears it.
func TestCodeAnchorNoteBookkeepingKeepsLiveReadiness(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, delta := readinessFixture(t)
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
	requireReadiness(t, store, true)

	var hash, version string
	var mtime int64
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT content_hash, indexer_version, mtime FROM notes WHERE path = 'note.md'`).Scan(&hash, &version, &mtime))
	require.NotEqual(t, codeanchor.NoteIndexerVersion, version, "the stamp must change the row")

	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"note.md"}, codeanchor.NoteIndexerVersion))
	requireReadiness(t, store, true)
	// Already stamped: nothing to write, nothing to restore.
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"note.md"}, codeanchor.NoteIndexerVersion))
	requireReadiness(t, store, true)
	require.NoError(t, store.UpsertNoteMetadataBatch(ctx, map[string]codeanchor.NoteIndexMeta{
		"note.md": {ContentHash: hash, IndexerVersion: codeanchor.NoteIndexerVersion, Mtime: mtime},
	}))
	requireReadiness(t, store, true)
	requireNoCheckpointRow(t, store)

	// A same-size rewrite in the same second differs only by content hash.
	require.NoError(t, store.UpsertNoteMetadataBatch(ctx, map[string]codeanchor.NoteIndexMeta{
		"note.md": {ContentHash: hash + "-rewritten", IndexerVersion: codeanchor.NoteIndexerVersion, Mtime: mtime},
	}))
	requireReadiness(t, store, false)
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"note.md"}, "v-next"))
	requireReadiness(t, store, false)
	requireNoCheckpointRow(t, store)
}

func requireNoCheckpointRow(t *testing.T, store *Store) {
	t.Helper()
	var rows int
	require.NoError(t, store.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM ontology_readiness_checkpoint`).Scan(&rows))
	require.Zero(t, rows, "keeping a live proof must not promote it into a checkpoint")
}

func TestApplyOntologyDeltaScopedValidationGuardsAndFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("scoped_path_skips_full_validator_and_clears_checkpoint", func(t *testing.T) {
		store, delta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta))

		// Simulate tracked metadata update that creates an active checkpoint.
		nextMeta := delta.Readiness.MetadataState
		nextMeta.NotesHash = "notes-v2"
		nextMeta.LoadedAt = 20
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State: nextMeta,
			Notes: []NoteMetadataRow{{
				Path: "note.md", Title: "Source", ContentHash: "source-v2", FormatID: "markdown",
				Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "provider-v1", ProjectionVersion: "projection-v1", SourceContentHash: "source-v2", UpdatedAt: 20},
			}},
			WikilinkEdges: []GraphDocEdgeRow{{SrcPath: "note.md", DstPath: "other.md", Kind: "wikilink"}},
		}))

		cp, err := store.GetOntologyReadinessCheckpoint(ctx, "provider-witness-v1")
		require.NoError(t, err)
		require.True(t, cp.Valid)

		fullCalled := 0
		scopedCalled := 0
		nextSchema := *delta.SchemaState
		nextSchema.NotesHash = nextMeta.NotesHash
		nextSchema.LoadedAt = 20
		delta2 := delta
		delta2.ReplacePaths = []string{"note.md"}
		delta2.SchemaState = &nextSchema
		delta2.Readiness = &OntologyReadinessPublication{
			SchemaState:   nextSchema,
			MetadataState: nextMeta,
			ProviderHash:  "provider-witness-v1",
			Validate: func(OntologyReadinessSnapshot) (bool, error) {
				fullCalled++
				return true, nil
			},
			ValidateScoped: func(snap OntologyReadinessSnapshot, verifiedPaths []string, cp OntologyReadinessCheckpoint, totalStates, totalAssessments int) (bool, error) {
				scopedCalled++
				require.Equal(t, []string{"note.md"}, verifiedPaths)
				require.Equal(t, 1, totalStates)
				require.Equal(t, 1, totalAssessments)
				return true, nil
			},
		}
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta2))
		require.Equal(t, 1, scopedCalled)
		require.Equal(t, 0, fullCalled, "valid scoped publication must not run full Validate")
		requireReadiness(t, store, true)

		var cpCount, pendingCount int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_readiness_checkpoint`).Scan(&cpCount))
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_readiness_pending`).Scan(&pendingCount))
		require.Zero(t, cpCount)
		require.Zero(t, pendingCount)
	})

	t.Run("full_replace_read_model_forces_full_validate", func(t *testing.T) {
		store, delta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta))

		fullCalled := 0
		scopedCalled := 0
		delta2 := delta
		delta2.FullRebuild = false
		delta2.ReadModels = []readmodel.NodeReadModel{{
			FullReplace: true,
			NotePaths:   []string{"note.md"},
			Nodes:       delta.ReadModels[0].Nodes,
			FieldValues: delta.ReadModels[0].FieldValues,
		}}
		delta2.Readiness = &OntologyReadinessPublication{
			SchemaState:   *delta.SchemaState,
			MetadataState: delta.Readiness.MetadataState,
			ProviderHash:  "provider-witness-v1",
			Validate: func(OntologyReadinessSnapshot) (bool, error) {
				fullCalled++
				return true, nil
			},
			ValidateScoped: func(OntologyReadinessSnapshot, []string, OntologyReadinessCheckpoint, int, int) (bool, error) {
				scopedCalled++
				return true, nil
			},
		}
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta2))
		require.Equal(t, 0, scopedCalled, "FullReplace read model must bypass scoped validation")
		require.Equal(t, 1, fullCalled)
	})

	t.Run("scoped_false_falls_back_to_authoritative_full_validate", func(t *testing.T) {
		store, delta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta))

		fullCalled := 0
		scopedCalled := 0
		delta2 := delta
		delta2.Readiness = &OntologyReadinessPublication{
			SchemaState:   *delta.SchemaState,
			MetadataState: delta.Readiness.MetadataState,
			ProviderHash:  "provider-witness-v1",
			Validate: func(OntologyReadinessSnapshot) (bool, error) {
				fullCalled++
				return false, nil
			},
			ValidateScoped: func(OntologyReadinessSnapshot, []string, OntologyReadinessCheckpoint, int, int) (bool, error) {
				scopedCalled++
				return false, nil
			},
		}
		require.ErrorContains(t, store.ApplyOntologyDelta(ctx, delta2), "completeness validation failed")
		require.Equal(t, 1, scopedCalled)
		require.Equal(t, 1, fullCalled)
	})

	t.Run("cross_note_node_id_conflict_includes_stolen_note_in_verified_paths", func(t *testing.T) {
		store, delta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta))

		var verified []string
		delta2 := OntologyDelta{
			SchemaState: delta.SchemaState,
			ReadModels: []readmodel.NodeReadModel{{
				NotePaths: []string{"other.md"},
				// Attempts to overwrite node:source (owned by note.md) under other.md.
				Nodes: []readmodel.NodeRow{{
					NodeID: "node:source", NotePath: "other.md", NodeRefJSON: "{}", NodeKind: "NOTE", TypeName: "Spec", SchemaHash: "schema-v1", UpdatedAt: 20,
				}},
			}},
			Readiness: &OntologyReadinessPublication{
				SchemaState:   *delta.SchemaState,
				MetadataState: delta.Readiness.MetadataState,
				ProviderHash:  "provider-witness-v1",
				Validate:      func(OntologyReadinessSnapshot) (bool, error) { return false, nil },
				ValidateScoped: func(_ OntologyReadinessSnapshot, verifiedPaths []string, _ OntologyReadinessCheckpoint, _, _ int) (bool, error) {
					verified = append([]string(nil), verifiedPaths...)
					return false, nil
				},
			},
		}
		require.Error(t, store.ApplyOntologyDelta(ctx, delta2))
		require.Contains(t, verified, "note.md", "existing owner of colliding node_id must enter verifiedPaths")
		require.Contains(t, verified, "other.md")
	})

	t.Run("pending_cap_drops_checkpoint_and_fails_closed", func(t *testing.T) {
		store, delta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
		bulk := make([]string, maxCheckpointPendingPaths+1)
		for i := range bulk {
			bulk[i] = fmt.Sprintf("notes/n-%04d.md", i)
		}
		require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
			cp, err := captureReadinessCheckpointTx(ctx, tx)
			if err != nil {
				return err
			}
			require.True(t, cp.Valid)
			if err := recordPendingPriorStateTx(ctx, tx, &cp, bulk); err != nil {
				return err
			}
			require.False(t, cp.Valid, "exceeding maxCheckpointPendingPaths must drop checkpoint")
			return nil
		}))
	})

	t.Run("pending_digest_rejects_partial_loss_modification_and_oversized_rows", func(t *testing.T) {
		for _, sub := range []struct {
			name   string
			tamper func(t *testing.T, s *Store)
		}{
			{
				name: "delete_pending_row",
				tamper: func(t *testing.T, s *Store) {
					_, err := s.db.ExecContext(ctx, `DELETE FROM ontology_readiness_pending WHERE note_path = 'note.md'`)
					require.NoError(t, err)
				},
			},
			{
				name: "modify_pending_row",
				tamper: func(t *testing.T, s *Store) {
					_, err := s.db.ExecContext(ctx, `UPDATE ontology_readiness_pending SET was_projectable = 0 WHERE note_path = 'note.md'`)
					require.NoError(t, err)
				},
			},
			{
				name: "insert_extra_pending_row",
				tamper: func(t *testing.T, s *Store) {
					_, err := s.db.ExecContext(ctx, `INSERT INTO ontology_readiness_pending(note_path, was_projectable, prior_assessment_json) VALUES ('rogue.md', 1, '')`)
					require.NoError(t, err)
				},
			},
			{
				name: "oversized_pending_table_even_with_matching_digest",
				tamper: func(t *testing.T, s *Store) {
					pending := map[string]OntologyReadinessPendingEntry{
						"note.md": {WasProjectable: true},
					}
					for i := 0; i < maxCheckpointPendingPaths; i++ {
						p := fmt.Sprintf("notes/extra-%04d.md", i)
						pending[p] = OntologyReadinessPendingEntry{}
						_, err := s.db.ExecContext(ctx, `INSERT INTO ontology_readiness_pending(note_path, was_projectable, prior_assessment_json) VALUES (?, 0, '')`, p)
						require.NoError(t, err)
					}
					_, err := s.db.ExecContext(ctx, `UPDATE ontology_readiness_checkpoint SET pending_digest = ? WHERE id = 1`, computeReadinessPendingDigest(pending))
					require.NoError(t, err)
				},
			},
		} {
			t.Run(sub.name, func(t *testing.T) {
				store, delta := readinessFixture(t)
				require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
				nextMeta := delta.Readiness.MetadataState
				nextMeta.NotesHash = "notes-v2"
				nextMeta.LoadedAt = 20
				require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
					State: nextMeta,
					Notes: []NoteMetadataRow{{
						Path: "note.md", Title: "Source", ContentHash: "source-v2", FormatID: "markdown",
						Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "provider-v1", ProjectionVersion: "projection-v1", SourceContentHash: "source-v2", UpdatedAt: 20},
					}},
					WikilinkEdges: []GraphDocEdgeRow{{SrcPath: "note.md", DstPath: "other.md", Kind: "wikilink"}},
				}))
				cpBefore, err := store.GetOntologyReadinessCheckpoint(ctx, "provider-witness-v1")
				require.NoError(t, err)
				require.True(t, cpBefore.Valid)

				sub.tamper(t, store)

				cpAfter, err := store.GetOntologyReadinessCheckpoint(ctx, "provider-witness-v1")
				require.NoError(t, err)
				require.False(t, cpAfter.Valid, "pending tampering or cap overflow must reject checkpoint")
			})
		}
	})
}

func TestSelectiveLinkDependentInvalidationInMetadataDelta(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*Store, NoteMetadataState) {
		t.Helper()
		s, err := Open(currentSchemaTestDBPath(t, "selective-invalidation.db"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.Close() })
		meta := NoteMetadataState{NotesHash: "h1", RawNotesHash: "r1", LoadedAt: 10, Ready: true}
		require.NoError(t, s.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
			State: meta,
			Notes: []NoteMetadataRow{
				{
					Path: "notes/target.md", Title: "Target", ContentHash: "t1", FormatID: "markdown",
					Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "t1", UpdatedAt: 10},
				},
				{
					Path: "notes/source.md", Title: "Source", ContentHash: "s1", FormatID: "markdown",
					Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "s1", UpdatedAt: 10},
				},
			},
			PropertyValues: []NotePropertyValueRow{
				{NotePath: "notes/target.md", PropertyName: "aliases", Source: NotePropertySourceFrontmatter, ValueText: "Alpha", ValueNorm: "alpha", ValueKind: NotePropertyValueString},
			},
		}))
		state := OntologySchemaState{SchemaHash: "sc1", NotesHash: meta.NotesHash, MaterializationVersion: 1, LoadedAt: 10, Ready: true, ErrorJSON: "[]"}
		require.NoError(t, s.ApplyOntologyDelta(ctx, OntologyDelta{
			SchemaState: &state,
			NoteStates: []OntologyNoteStateRow{
				{NotePath: "notes/target.md", InputFingerprint: "ft1", SchemaHash: "sc1", ResolvedType: "Record", UpdatedAt: 10},
				{NotePath: "notes/source.md", InputFingerprint: "fs1", SchemaHash: "sc1", ResolvedType: "Record", UpdatedAt: 10},
			},
			ReadModels: []readmodel.NodeReadModel{{
				NotePaths: []string{"notes/target.md", "notes/source.md"},
				Nodes: []readmodel.NodeRow{
					{NodeID: "n:t", NotePath: "notes/target.md", NodeRefJSON: "{}", NodeKind: "NOTE", TypeName: "Record", SchemaHash: "sc1", UpdatedAt: 10},
					{NodeID: "n:s", NotePath: "notes/source.md", NodeRefJSON: "{}", NodeKind: "NOTE", TypeName: "Record", SchemaHash: "sc1", UpdatedAt: 10},
				},
				LinkDependencies: []readmodel.LinkDependencyRow{
					{SourceNotePath: "notes/source.md", NodeID: "n:s", TypeName: "Record", FieldName: "peer", TargetInput: "Alpha", TargetInputNorm: "alpha", ResolvedTargetNotePath: "notes/target.md", ResolvedTargetTypeName: "Record", SchemaHash: "sc1", UpdatedAt: 10},
				},
			}},
		}))
		return s, meta
	}

	hasSourceState := func(t *testing.T, s *Store) bool {
		t.Helper()
		states, err := s.OntologyNoteStatesByPaths(ctx, []string{"notes/source.md"})
		require.NoError(t, err)
		_, ok := states["notes/source.md"]
		return ok
	}

	t.Run("unchanged_aliases_preserves_dependent_state", func(t *testing.T) {
		s, meta := setup(t)
		meta.NotesHash, meta.LoadedAt = "h2", 20
		require.NoError(t, s.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State: meta,
			Notes: []NoteMetadataRow{{
				Path: "notes/target.md", Title: "Target", ContentHash: "t2", FormatID: "markdown",
				Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "t2", UpdatedAt: 20},
			}},
			PropertyValues: []NotePropertyValueRow{
				{NotePath: "notes/target.md", PropertyName: "aliases", Source: NotePropertySourceFrontmatter, ValueText: "Alpha", ValueNorm: "alpha", ValueKind: NotePropertyValueString},
			},
		}))
		require.True(t, hasSourceState(t, s))
	})

	t.Run("alias_change_with_mixed_case_key_invalidates_dependent", func(t *testing.T) {
		s, meta := setup(t)
		meta.NotesHash, meta.LoadedAt = "h2", 20
		require.NoError(t, s.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State: meta,
			Notes: []NoteMetadataRow{{
				Path: "notes/target.md", Title: "Target", ContentHash: "t2", FormatID: "markdown",
				Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "t2", UpdatedAt: 20},
			}},
			PropertyValues: []NotePropertyValueRow{
				{NotePath: "notes/target.md", PropertyName: "Aliases", Source: NotePropertySourceFrontmatter, ValueText: "Beta", ValueNorm: "beta", ValueKind: NotePropertyValueString},
			},
		}))
		require.False(t, hasSourceState(t, s))
	})

	t.Run("fatal_transition_invalidates_dependent", func(t *testing.T) {
		s, meta := setup(t)
		meta.NotesHash, meta.LoadedAt = "h2", 20
		require.NoError(t, s.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State: meta,
			Notes: []NoteMetadataRow{{
				Path: "notes/target.md", Title: "Target", ContentHash: "t2", FormatID: "markdown",
				Projection: NoteProjectionState{Status: NoteProjectionStatusFatal, ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "t2", DiagnosticCode: "bad", DiagnosticDetail: "bad yaml", UpdatedAt: 20},
			}},
		}))
		require.False(t, hasSourceState(t, s))
	})

	t.Run("omitted_status_invalidates_dependent", func(t *testing.T) {
		s, meta := setup(t)
		meta.NotesHash, meta.LoadedAt = "h2", 20
		require.NoError(t, s.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State: meta,
			Notes: []NoteMetadataRow{{
				Path: "notes/target.md", Title: "Target", ContentHash: "t2", FormatID: "markdown",
				Projection: NoteProjectionState{ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "t2", UpdatedAt: 20},
			}},
			PropertyValues: []NotePropertyValueRow{
				{NotePath: "notes/target.md", PropertyName: "aliases", Source: NotePropertySourceFrontmatter, ValueText: "Alpha", ValueNorm: "alpha", ValueKind: NotePropertyValueString},
			},
		}))
		require.False(t, hasSourceState(t, s), "omitted projection status normalizes to stale and must invalidate dependents")
	})

	t.Run("unmaterialized_target_without_ontology_state_invalidates_dependent", func(t *testing.T) {
		s, meta := setup(t)
		_, err := s.db.ExecContext(ctx, `DELETE FROM ontology_note_state WHERE note_path = 'notes/target.md'`)
		require.NoError(t, err)
		meta.NotesHash, meta.LoadedAt = "h2", 20
		require.NoError(t, s.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State: meta,
			Notes: []NoteMetadataRow{{
				Path: "notes/target.md", Title: "Target", ContentHash: "t2", FormatID: "markdown",
				Projection: NoteProjectionState{Status: NoteProjectionStatusCurrent, ProviderVersion: "p1", ProjectionVersion: "v1", SourceContentHash: "t2", UpdatedAt: 20},
			}},
			PropertyValues: []NotePropertyValueRow{
				{NotePath: "notes/target.md", PropertyName: "aliases", Source: NotePropertySourceFrontmatter, ValueText: "Alpha", ValueNorm: "alpha", ValueKind: NotePropertyValueString},
			},
		}))
		require.False(t, hasSourceState(t, s))
	})

	t.Run("deletion_invalidates_dependent", func(t *testing.T) {
		s, meta := setup(t)
		meta.NotesHash, meta.LoadedAt = "h2", 20
		require.NoError(t, s.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:        meta,
			DeletedPaths: []string{"notes/target.md"},
		}))
		require.False(t, hasSourceState(t, s))
	})
}
