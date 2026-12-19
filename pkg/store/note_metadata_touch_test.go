package store

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func touchTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(currentSchemaTestDBPath(t, "touch.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func seedTouchMetadata(t *testing.T, ctx context.Context, store *Store) NoteMetadataState {
	t.Helper()
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "notes-hash", RawNotesHash: "raw-hash", LoadedAt: 42, Ready: true},
		Notes: []NoteMetadataRow{
			{Path: "notes/source.md", Title: "Source", ContentHash: "a", Mtime: 10, Size: 100},
			{Path: "notes/target.md", Title: "Target", ContentHash: "b", Mtime: 11, Size: 120},
		},
		PropertyValues: []NotePropertyValueRow{
			{NotePath: "notes/source.md", PropertyName: "type", Source: NotePropertySourceFrontmatter, ValueText: "Note", ValueNorm: "note", ValueKind: NotePropertyValueString},
		},
		Tags:            []NoteTagRow{{NotePath: "notes/source.md", TagNorm: "topic/source"}},
		FragmentTargets: []NoteFragmentTargetRow{{NotePath: "notes/target.md", Kind: NoteFragmentTargetHeading, Target: "Target", TargetNorm: "target", Ordinal: 1}},
		WikilinkEdges:   []GraphDocEdgeRow{{SrcPath: "notes/source.md", DstPath: "notes/target.md", Kind: "wikilink"}},
	}))
	state, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	return state
}

func derivedRowDump(t *testing.T, ctx context.Context, store *Store) []string {
	t.Helper()
	out := []string{}
	for _, query := range []string{
		`SELECT n.path, p.property_id, p.value_text, p.value_norm FROM note_property_values p JOIN notes n ON n.id = p.note_id ORDER BY 1,2,3`,
		`SELECT n.path, t.tag_norm FROM note_tags t JOIN notes n ON n.id = t.note_id ORDER BY 1,2`,
		`SELECT n.path, m.target_kind, m.target_text, m.ordinal FROM note_fragment_targets m JOIN notes n ON n.id = m.note_id ORDER BY 1,2,3,4`,
		`SELECT src_path, dst_path, kind FROM graph_doc_edges ORDER BY 1,2,3`,
	} {
		rows, err := store.db.QueryContext(ctx, query)
		require.NoError(t, err)
		for rows.Next() {
			cols, err := rows.Columns()
			require.NoError(t, err)
			values := make([]any, len(cols))
			pointers := make([]any, len(cols))
			for i := range values {
				pointers[i] = &values[i]
			}
			require.NoError(t, rows.Scan(pointers...))
			out = append(out, fmt.Sprintf("%v", values))
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
	}
	return out
}

func TestApplyNoteMetadataDeltaSourceTouchesUpdateOnlyFreshnessColumns(t *testing.T) {
	ctx := context.Background()
	store := touchTestStore(t)
	state := seedTouchMetadata(t, ctx, store)
	before := derivedRowDump(t, ctx, store)
	fingerprintBefore, err := store.GraphWebFingerprint(ctx)
	require.NoError(t, err)

	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: state,
		SourceTouches: []NoteSourceTouch{
			{Path: "notes/source.md", Mtime: 900, Size: 100},
			{Path: "notes/target.md", Mtime: 901, Size: 120},
		},
	}))

	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/source.md", "notes/target.md"})
	require.NoError(t, err)
	require.Equal(t, int64(900), rows["notes/source.md"].Mtime)
	require.Equal(t, int64(901), rows["notes/target.md"].Mtime)
	require.Equal(t, "a", rows["notes/source.md"].ContentHash)

	require.Equal(t, before, derivedRowDump(t, ctx, store))
	updated, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.Equal(t, state, updated)
	fingerprintAfter, err := store.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	require.Equal(t, fingerprintBefore, fingerprintAfter, "an mtime-only note write must not bump the graph revision")
}

func TestApplyNoteMetadataDeltaSourceTouchesRejectRewrittenPaths(t *testing.T) {
	ctx := context.Background()
	store := touchTestStore(t)
	state := seedTouchMetadata(t, ctx, store)

	err := store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:         state,
		Notes:         []NoteMetadataRow{{Path: "notes/source.md", Title: "Source", ContentHash: "c", Mtime: 20, Size: 130}},
		SourceTouches: []NoteSourceTouch{{Path: "notes/source.md", Mtime: 900, Size: 100}},
	})
	require.ErrorContains(t, err, "notes/source.md")

	err = store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:         state,
		DeletedPaths:  []string{"notes/target.md"},
		SourceTouches: []NoteSourceTouch{{Path: "notes/target.md", Mtime: 900, Size: 120}},
	})
	require.ErrorContains(t, err, "notes/target.md")
}

func TestApplyNoteMetadataDeltaSourceTouchesIgnoreMissingPaths(t *testing.T) {
	ctx := context.Background()
	store := touchTestStore(t)
	state := seedTouchMetadata(t, ctx, store)

	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:         state,
		SourceTouches: []NoteSourceTouch{{Path: "notes/gone.md", Mtime: 900, Size: 10}},
	}))
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/gone.md"})
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestPureSourceTouchDeltaCoversEveryNoteMetadataDeltaField(t *testing.T) {
	typ := reflect.TypeOf(NoteMetadataDelta{})
	var got []string
	for i := 0; i < typ.NumField(); i++ {
		got = append(got, typ.Field(i).Name)
	}
	require.Equal(t, []string{
		"State",
		"Notes",
		"PropertyValues",
		"Tags",
		"FragmentTargets",
		"ProjectionDiagnostics",
		"SearchRegions",
		"LinkInputs",
		"ProjectionPayloads",
		"WikilinkEdges",
		"DeletedPaths",
		"SourceTouches",
		"AffectedLinkKeys",
		"FullLinkRebuild",
	}, got, "audit isPureSourceTouchDelta whenever NoteMetadataDelta gains or renames fields")
}

func TestApplyNoteMetadataDeltaPureSourceTouchPreservesValidOntologyReadinessProof(t *testing.T) {
	ctx := context.Background()
	store, delta := readinessFixture(t)
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
	requireReadiness(t, store, true)

	state, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	proofBefore, err := store.GetOntologyReadiness(ctx, "provider-witness-v1")
	require.NoError(t, err)
	require.True(t, proofBefore.Ready)
	fingerprintBefore, err := store.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	writeGenBefore, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	derivedBefore := derivedRowDump(t, ctx, store)

	// 1. Pure freshness touch updates mtime/size, advances write_generation,
	// keeps graph revision steady, and preserves the exact prior readiness proof.
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: state,
		SourceTouches: []NoteSourceTouch{
			{Path: "note.md", Mtime: 900, Size: 256},
		},
	}))

	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"note.md"})
	require.NoError(t, err)
	require.Equal(t, int64(900), rows["note.md"].Mtime)
	require.Equal(t, int64(256), rows["note.md"].Size)
	require.Equal(t, "source-v1", rows["note.md"].ContentHash)
	require.Equal(t, derivedBefore, derivedRowDump(t, ctx, store))

	proofAfter, err := store.GetOntologyReadiness(ctx, "provider-witness-v1")
	require.NoError(t, err)
	require.Equal(t, proofBefore, proofAfter)
	otherProvider, err := store.GetOntologyReadiness(ctx, "provider-witness-v2")
	require.NoError(t, err)
	require.False(t, otherProvider.Ready, "preserving proof must keep exact provider witness")

	fingerprintAfter, err := store.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	require.Equal(t, fingerprintBefore, fingerprintAfter)
	writeGenAfter, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.Greater(t, writeGenAfter, writeGenBefore, "mtime refresh must advance write_generation")

	// 2. No-op touch (unchanged values) and missing path keep the valid proof intact.
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: state,
		SourceTouches: []NoteSourceTouch{
			{Path: "note.md", Mtime: 900, Size: 256},
			{Path: "notes/missing.md", Mtime: 901, Size: 10},
		},
	}))
	requireReadiness(t, store, true)

	// 3. Duplicate paths in one pure touch batch converge cleanly and keep the proof.
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: state,
		SourceTouches: []NoteSourceTouch{
			{Path: "note.md", Mtime: 905, Size: 256},
			{Path: "note.md", Mtime: 910, Size: 256},
		},
	}))
	rows, err = store.CurrentNoteMetadataRowsByPaths(ctx, []string{"note.md"})
	require.NoError(t, err)
	require.Equal(t, int64(910), rows["note.md"].Mtime)
	requireReadiness(t, store, true)

	// 4. Proof survives store reopen.
	var seq int
	var dbName, dbPath string
	require.NoError(t, store.db.QueryRowContext(ctx, `PRAGMA database_list`).Scan(&seq, &dbName, &dbPath))
	require.NoError(t, store.Close())
	reopened, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	requireReadiness(t, reopened, true)
	rows, err = reopened.CurrentNoteMetadataRowsByPaths(ctx, []string{"note.md"})
	require.NoError(t, err)
	require.Equal(t, int64(910), rows["note.md"].Mtime)

	// 5. Direct SQL update of mtime/size still fires the retained trigger and clears the proof.
	_, err = reopened.db.ExecContext(ctx, `UPDATE notes SET mtime = mtime + 1 WHERE path = 'note.md'`)
	require.NoError(t, err)
	requireReadiness(t, reopened, false)
}

func TestApplyNoteMetadataDeltaPureSourceTouchFailsClosedIfTriggerMissing(t *testing.T) {
	ctx := context.Background()
	store, delta := readinessFixture(t)
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
	state, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)

	_, err = store.db.ExecContext(ctx, `DROP TRIGGER ontology_readiness_notes_UPDATE`)
	require.NoError(t, err)

	err = store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:         state,
		SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 999, Size: 123}},
	})
	require.Error(t, err, "plain INSERT proof restore must fail loudly if the notes UPDATE trigger did not fire")

	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"note.md"})
	require.NoError(t, err)
	require.NotEqual(t, int64(999), rows["note.md"].Mtime, "failed restore must roll back mtime update")
}

func TestApplyNoteMetadataDeltaImpureDeltasClearOntologyReadinessProof(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		mutate func(state NoteMetadataState) NoteMetadataDelta
	}{
		{
			name: "notes_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State: state,
					Notes: []NoteMetadataRow{{
						Path: "other.md", Title: "Other", ContentHash: "other-v1", FormatID: "markdown",
						Projection: NoteProjectionState{Status: NoteProjectionStatusStale, UpdatedAt: state.LoadedAt},
					}},
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "deleted_paths_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:         state,
					DeletedPaths:  []string{"other.md"},
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "property_values_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:          state,
					PropertyValues: []NotePropertyValueRow{{NotePath: "note.md", PropertyName: "k", ValueText: "v"}},
					SourceTouches:  []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "tags_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:         state,
					Tags:          []NoteTagRow{{NotePath: "note.md", TagNorm: "tag"}},
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "fragment_targets_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:           state,
					FragmentTargets: []NoteFragmentTargetRow{{NotePath: "note.md", Kind: NoteFragmentTargetHeading, Target: "H", TargetNorm: "h"}},
					SourceTouches:   []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "projection_diagnostics_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:                 state,
					ProjectionDiagnostics: []NoteProjectionDiagnosticRow{{NotePath: "note.md", Code: "c", Category: "cat", Message: "m", AffectedOperation: "op"}},
					SourceTouches:         []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "search_regions_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:         state,
					SearchRegions: []NoteSearchRegionRow{{NotePath: "note.md", Origin: "body", Kind: "text", Text: "x"}},
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "link_inputs_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:         state,
					LinkInputs:    []NoteLinkInputRow{{NotePath: "note.md", LookupKey: "other"}},
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "projection_payloads_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:              state,
					ProjectionPayloads: []NoteProjectionPayloadRow{{NotePath: "note.md", JSON: "{}"}},
					SourceTouches:      []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "wikilink_edges_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:         state,
					WikilinkEdges: []GraphDocEdgeRow{{SrcPath: "note.md", DstPath: "other.md", Kind: "wikilink"}},
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "affected_link_keys_non_empty",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:            state,
					AffectedLinkKeys: []string{"other"},
					SourceTouches:    []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "full_link_rebuild_true",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:           state,
					FullLinkRebuild: true,
					SourceTouches:   []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "state_notes_hash_changed",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				state.NotesHash = "notes-v2"
				return NoteMetadataDelta{
					State:         state,
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "state_raw_notes_hash_changed",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				state.RawNotesHash = "raw-v2"
				return NoteMetadataDelta{
					State:         state,
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "state_loaded_at_changed",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				state.LoadedAt++
				return NoteMetadataDelta{
					State:         state,
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "state_loaded_at_zero",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				state.LoadedAt = 0
				return NoteMetadataDelta{
					State:         state,
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "state_ready_false",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				state.Ready = false
				return NoteMetadataDelta{
					State:         state,
					SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
				}
			},
		},
		{
			name: "empty_source_touches",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{State: state}
			},
		},
		{
			name: "whitespace_only_source_touches",
			mutate: func(state NoteMetadataState) NoteMetadataDelta {
				return NoteMetadataDelta{
					State:         state,
					SourceTouches: []NoteSourceTouch{{Path: "   ", Mtime: 900, Size: 10}},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, ontDelta := readinessFixture(t)
			require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
			requireReadiness(t, store, true)

			state, err := store.GetNoteMetadataState(ctx)
			require.NoError(t, err)
			require.NoError(t, store.ApplyNoteMetadataDelta(ctx, tc.mutate(state)))
			requireReadiness(t, store, false)
		})
	}
}

func TestApplyNoteMetadataDeltaPureSourceTouchRecoveryAndInvalidProofGates(t *testing.T) {
	ctx := context.Background()

	t.Run("missing_prior_proof_is_not_synthesized", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		_, err := store.db.ExecContext(ctx, `DELETE FROM ontology_readiness`)
		require.NoError(t, err)

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		}))
		requireReadiness(t, store, false)
		rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"note.md"})
		require.NoError(t, err)
		require.Equal(t, int64(900), rows["note.md"].Mtime)
	})

	t.Run("mismatched_prior_proof_is_purged", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		_, err := store.db.ExecContext(ctx, `
			INSERT OR REPLACE INTO ontology_readiness (
				id, schema_hash, notes_hash, raw_notes_hash, metadata_loaded_at,
				materialization_version, ontology_loaded_at, provider_hash, error_json
			) VALUES (1, 'wrong-schema', 'notes-v1', 'raw-v1', 10, 1, 10, 'provider-witness-v1', '[]')
		`)
		require.NoError(t, err)

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		}))
		var count int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_readiness`).Scan(&count))
		require.Zero(t, count, "stale/mismatched readiness proof must be purged on fallback")
	})

	t.Run("pending_ownership_reconciliation_clears_proof", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		require.NoError(t, store.SetMetadata(ctx, ownershipReconciliationGenerationMetadataKey, "2"))
		require.NoError(t, store.SetMetadata(ctx, ownershipReconciliationAcknowledgedMetadataKey, "1"))

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		}))
		requireReadiness(t, store, false)
	})

	t.Run("unready_derived_work_clears_proof", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		_, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "note.md"}})
		require.NoError(t, err)

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		}))
		requireReadiness(t, store, false)
	})

	t.Run("ready_derived_work_preserves_proof", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		work, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "note.md"}})
		require.NoError(t, err)
		require.NoError(t, store.ActivateDerivedWork(ctx, work))

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		}))
		requireReadiness(t, store, true)
	})

	t.Run("duplicate_note_metadata_state_rows_force_fallback", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		// Insert a stale older row, then restore the proof to simulate unexpected multi-row state.
		_, err := store.db.ExecContext(ctx, `INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready) VALUES ('older', 'raw-older', 1, 1)`)
		require.NoError(t, err)
		_, err = store.db.ExecContext(ctx, `
			INSERT INTO ontology_readiness (
				id, schema_hash, notes_hash, raw_notes_hash, metadata_loaded_at,
				materialization_version, ontology_loaded_at, provider_hash, error_json
			) VALUES (1, 'schema-v1', 'notes-v1', 'raw-v1', 10, 1, 10, 'provider-witness-v1', '[]')
		`)
		require.NoError(t, err)

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		}))
		var stateRows int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM note_metadata_state`).Scan(&stateRows))
		require.Equal(t, 1, stateRows)
		requireReadiness(t, store, false)
	})

	t.Run("rollback_on_update_error_keeps_prior_proof_and_mtime", func(t *testing.T) {
		store, ontDelta := readinessFixture(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
		_, err := store.db.ExecContext(ctx, `CREATE TRIGGER reject_touch_update BEFORE UPDATE ON notes BEGIN SELECT RAISE(ABORT, 'injected touch failure'); END`)
		require.NoError(t, err)

		state, err := store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		err = store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 900, Size: 10}},
		})
		require.ErrorContains(t, err, "injected touch failure")
		requireReadiness(t, store, true)
		rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"note.md"})
		require.NoError(t, err)
		require.Equal(t, int64(0), rows["note.md"].Mtime)
	})
}

func TestApplyNoteMetadataDeltaPureSourceTouchConcurrentReadersAndInvalidation(t *testing.T) {
	ctx := context.Background()
	store, ontDelta := readinessFixture(t)
	require.NoError(t, store.ApplyOntologyDelta(ctx, ontDelta))
	state, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)

	// 1. Concurrent readers must never observe a torn missing proof during pure freshness writes.
	var stop atomic.Bool
	var torn atomic.Bool
	var readerErr atomic.Value
	var wg sync.WaitGroup
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				st, err := store.GetOntologyReadiness(ctx, "provider-witness-v1")
				if err != nil {
					readerErr.Store(err)
					return
				}
				if !st.Ready {
					torn.Store(true)
					return
				}
			}
		}()
	}

	for i := int64(1); i <= 40; i++ {
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
			State:         state,
			SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 1000 + i, Size: 64}},
		}))
	}
	stop.Store(true)
	wg.Wait()
	if errVal := readerErr.Load(); errVal != nil {
		require.NoError(t, errVal.(error))
	}
	require.False(t, torn.Load(), "readers must never observe ontology_readiness cleared mid-transaction")
	requireReadiness(t, store, true)

	// 2. Interleaved invalidation under the store writer lock must never be undone by later pure touches.
	var invalidated atomic.Bool
	var writeWg sync.WaitGroup
	writeErrCh := make(chan error, 2)
	writeWg.Add(2)
	go func() {
		defer writeWg.Done()
		for i := int64(1); i <= 30; i++ {
			if err := store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
				State:         state,
				SourceTouches: []NoteSourceTouch{{Path: "note.md", Mtime: 2000 + i, Size: 64}},
			}); err != nil {
				writeErrCh <- err
				return
			}
		}
	}()
	go func() {
		defer writeWg.Done()
		if err := store.ApplyOntologyDelta(ctx, OntologyDelta{
			ReadModels: []readmodel.NodeReadModel{{NotePaths: []string{"note.md"}}},
		}); err != nil {
			writeErrCh <- err
			return
		}
		invalidated.Store(true)
	}()
	writeWg.Wait()
	close(writeErrCh)
	for err := range writeErrCh {
		require.NoError(t, err)
	}
	require.True(t, invalidated.Load())
	requireReadiness(t, store, false)
}
