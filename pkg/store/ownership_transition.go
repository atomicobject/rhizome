package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
)

// OwnershipTarget is the configured durable domain for one authored path.
//
// Code targets intentionally do not carry code artifacts: a later code-index
// batch owns their publication. This transition first removes any note state,
// making the hand-off free of simultaneous note and code identity.
type OwnershipTarget string

const (
	OwnershipTargetNote    OwnershipTarget = "note"
	OwnershipTargetCode    OwnershipTarget = "code"
	OwnershipTargetUnowned OwnershipTarget = "unowned"
)

// NoteSourceState is the source identity and provider provenance that survives
// when an owned note has no usable derived projection. It deliberately omits
// metadata, link, search, and ontology facts; those remain later projector
// responsibilities. Stale is allowed without a diagnostic so discovery can
// durably record a valid source before a provider projection is available.
type NoteSourceState struct {
	Title             string
	FormatID          string
	ContentHash       string
	Mtime             int64
	Size              int64
	ProviderVersion   string
	ProjectionVersion string
	Status            NoteProjectionStatus
	DiagnosticCode    string
	DiagnosticDetail  string
	ObservedAt        int64
}

// OwnershipTransition changes one path's durable owner. Note is required only
// for a note target. Inputs are fully derived before ApplyOwnershipTransitions;
// it performs no provider, filesystem, or network work inside its transaction.
type OwnershipTransition struct {
	Path   string
	Target OwnershipTarget
	Note   *NoteSourceState
	// RefreshInPlace requires a current, same-provider note owner and a
	// prepared scoped metadata replacement. Close readiness before ingestion
	// without retiring artifacts that the destination lanes replace in place.
	RefreshInPlace bool
	// UpgradeProjectionInPlace requires an existing current note with identical
	// bytes and format and no code owner. A version change marks the projection
	// stale until metadata publication, preserving structural and semantic rows.
	// Submit once per path, either at discovery or after preparation.
	UpgradeProjectionInPlace bool
}

// OwnershipTransitionResult identifies durable artifacts that need caller-side
// cache invalidation or rederivation after a committed transition. Affected
// source paths include every non-transitioned source whose ontology, graph, or
// doc-link evidence was removed because one of its targets retired.
type OwnershipTransitionResult struct {
	AffectedSourcePaths      []string
	AffectedAnchorIDs        []int64
	TransitionedPaths        []string
	RetiredOntologyRoots     []OntologyPublishedRoot
	ReconciliationGeneration int64
}

// ApplyOwnershipTransitions atomically clears previous durable ownership and
// publishes note source provenance for every supplied path.
//
// Full indexing invokes this seam through the queued ownership-transition
// control, which fences preceding writes before this transaction begins.
func (s *Store) ApplyOwnershipTransitions(ctx context.Context, transitions []OwnershipTransition) (OwnershipTransitionResult, error) {
	if s == nil || s.db == nil {
		return OwnershipTransitionResult{}, fmt.Errorf("ownership transition store is required")
	}
	normalized, err := normalizeOwnershipTransitions(transitions)
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	if len(normalized) == 0 {
		return OwnershipTransitionResult{}, nil
	}

	ctx = indexingperf.WithOp(ctx, "intel.apply_ownership_transition")
	result := OwnershipTransitionResult{}
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if len(normalized) > 0 && normalized[0].RefreshInPlace {
			var err error
			result, err = beginOwnershipNoteRefreshTx(ctx, tx, normalized)
			return err
		}
		cp, err := captureReadinessCheckpointTx(ctx, tx)
		if err != nil {
			return err
		}
		batch, err := ownershipEffectiveTransitionsTx(ctx, tx, normalized)
		if err != nil {
			return err
		}
		result = OwnershipTransitionResult{TransitionedPaths: batch.transitionedPaths}
		if len(batch.transitionedPaths) == 0 {
			return nil
		}
		if err := recordPendingPriorStateTx(ctx, tx, &cp, batch.transitionedPaths); err != nil {
			return err
		}
		if err := s.retireOwnershipBatchTx(ctx, tx, batch, &result, &cp); err != nil {
			return err
		}
		if err := upsertOwnershipNoteSourcesTx(ctx, tx, batch.sources); err != nil {
			return err
		}
		if len(batch.upgrades) > 0 {
			ids := make(map[string]int64, len(batch.upgrades))
			for _, row := range batch.upgrades {
				ids[row.Path] = row.NoteID
			}
			if err := upsertNoteProjectionStates(ctx, tx, ids, batch.upgrades, 0); err != nil {
				return err
			}
		}
		// This seam changes notes outside the legacy metadata snapshot/delta
		// writer. Dropping readiness prevents its XOR freshness hash from
		// incorrectly treating the partly-derived note set as current.
		if err := invalidateOwnershipMetadataStateTx(ctx, tx); err != nil {
			return err
		}
		generation, err := advanceOwnershipReconciliationGenerationTx(ctx, tx)
		if err != nil {
			return err
		}
		result.ReconciliationGeneration = generation
		if cp.Valid {
			cp.ReconciliationGeneration = generation
			return writeOntologyReadinessCheckpointTx(ctx, tx, cp)
		}
		return nil
	})
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	result.AffectedAnchorIDs = sortedUniqueInt64(result.AffectedAnchorIDs)
	result.TransitionedPaths = sortedUniqueStrings(result.TransitionedPaths)
	return result, nil
}

func (s *Store) retireOwnershipBatchTx(ctx context.Context, tx *sql.Tx, batch ownershipBatch, result *OwnershipTransitionResult, cp *OntologyReadinessCheckpoint) error {
	if len(batch.retirePaths) == 0 {
		return nil
	}
	sources, err := ownershipAffectedSourcePathsTx(ctx, tx, batch.retirePaths)
	if err != nil {
		return err
	}
	result.AffectedSourcePaths = filterTransitionedSourcePaths(sources, batch.retirePaths)
	if err := recordOwnershipRetirePendingTx(ctx, tx, cp, batch.retirePaths, result.AffectedSourcePaths); err != nil {
		return err
	}
	if err := invalidateOntologyNoteStatesTx(ctx, tx, result.AffectedSourcePaths); err != nil {
		return err
	}
	// Clearing the version makes the next run index these unchanged notes again
	// if this one stops here: their links may resolve differently now.
	for batch := range slices.Chunk(result.AffectedSourcePaths, 400) {
		holders, args := placeholders(batch)
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`UPDATE notes SET indexer_version = '' WHERE path IN (%s)`, holders), args...); err != nil {
			return err
		}
	}
	result.RetiredOntologyRoots, err = ontologyPublishedRootsByPathsTx(ctx, tx, batch.retirePaths)
	if err != nil {
		return err
	}
	for paths := range slices.Chunk(batch.codePaths, 400) {
		if err := s.deleteCodeOwnedArtifactsForPathsTx(ctx, tx, paths); err != nil {
			return err
		}
	}
	// Direct saves can leave sections and semantic rows after both the
	// note and its ontology node have disappeared.
	for paths := range slices.Chunk(batch.retirePaths, 400) {
		if err := s.deleteIntelDocSectionsByPathsTx(ctx, tx, paths); err != nil {
			return err
		}
		if err := s.deleteOwnershipOntologyForPathsTx(ctx, tx, paths); err != nil {
			return err
		}
	}
	for paths := range slices.Chunk(batch.notePaths, 400) {
		ids, err := s.deleteNoteOwnedArtifactsForPathsTx(ctx, tx, paths)
		if err != nil {
			return err
		}
		result.AffectedAnchorIDs = append(result.AffectedAnchorIDs, ids...)
	}
	// Graph and reverse-index evidence can outlive either owner root.
	if err := deleteOwnershipLinksTx(ctx, tx, batch.retirePaths); err != nil {
		return err
	}
	if err := deleteIntelReverseIndexByPathBatchesTx(ctx, tx, batch.retirePaths); err != nil {
		return err
	}
	return nil
}

func ownershipSourceStateMatchesRow(state NoteSourceState, row NoteMetadataRow) bool {
	return state.Title == row.Title &&
		state.FormatID == row.FormatID &&
		state.ContentHash == row.ContentHash &&
		state.Mtime == row.Mtime &&
		state.Size == row.Size &&
		state.ProviderVersion == row.Projection.ProviderVersion &&
		state.ProjectionVersion == row.Projection.ProjectionVersion &&
		state.Status == row.Projection.Status &&
		state.DiagnosticCode == row.Projection.DiagnosticCode &&
		state.DiagnosticDetail == row.Projection.DiagnosticDetail &&
		state.ContentHash == row.Projection.SourceContentHash
}

// ownershipSourceObservationMatchesRow recognizes a full-index discovery
// observation for a source that is already durably current or fatal. The
// discovery stage intentionally records stale before provider projection; it
// must not clear derived evidence when the authored bytes and provider
// envelope are unchanged. Projected title, status, and filesystem timestamps
// can differ because they are not part of that authored-source identity.
func ownershipSourceObservationMatchesRow(state NoteSourceState, row NoteMetadataRow) bool {
	return state.Status == NoteProjectionStatusStale &&
		state.DiagnosticCode == "" &&
		state.DiagnosticDetail == "" &&
		state.ContentHash != "" &&
		state.FormatID == row.FormatID &&
		state.ContentHash == row.ContentHash &&
		state.ContentHash == row.Projection.SourceContentHash &&
		state.ProviderVersion == row.Projection.ProviderVersion &&
		state.ProjectionVersion == row.Projection.ProjectionVersion &&
		(row.Projection.Status == NoteProjectionStatusCurrent || row.Projection.Status == NoteProjectionStatusFatal)
}

// ownershipPreparedCurrentMatchesRow is the provider-result fixed point.
// Prepared current projections may carry a different display title or a newer
// observation timestamp for the same authored bytes. Those fields must not
// create ownership churn; a changed content hash or provider envelope remains
// effective. Fatal-to-current intentionally does not match here.
func ownershipPreparedCurrentMatchesRow(state NoteSourceState, row NoteMetadataRow) bool {
	return state.Status == NoteProjectionStatusCurrent &&
		state.DiagnosticCode == "" &&
		state.DiagnosticDetail == "" &&
		state.ContentHash != "" &&
		row.Projection.Status == NoteProjectionStatusCurrent &&
		state.FormatID == row.FormatID &&
		state.ContentHash == row.ContentHash &&
		state.ContentHash == row.Projection.SourceContentHash &&
		state.ProviderVersion == row.Projection.ProviderVersion &&
		state.ProjectionVersion == row.Projection.ProjectionVersion
}

func normalizeOwnershipTransitions(transitions []OwnershipTransition) ([]OwnershipTransition, error) {
	if len(transitions) == 0 {
		return nil, nil
	}
	if err := validateRefreshInPlaceBatch(transitions); err != nil {
		return nil, err
	}
	out := make([]OwnershipTransition, 0, len(transitions))
	seen := make(map[string]struct{}, len(transitions))
	for _, transition := range transitions {
		path, err := normalizeOwnershipPath(transition.Path)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[path]; exists {
			return nil, fmt.Errorf("ownership transition repeats path %q", path)
		}
		seen[path] = struct{}{}
		transition.Path = path
		if transition.UpgradeProjectionInPlace && (transition.RefreshInPlace || transition.Target != OwnershipTargetNote ||
			transition.Note == nil || (transition.Note.Status != NoteProjectionStatusCurrent && transition.Note.Status != NoteProjectionStatusStale)) {
			return nil, fmt.Errorf("in-place projection upgrade for %q requires a current or stale note without refresh", path)
		}
		if transition.RefreshInPlace && (transition.Target != OwnershipTargetNote ||
			transition.Note == nil || transition.Note.Status != NoteProjectionStatusCurrent) {
			return nil, fmt.Errorf("in-place refresh requires prepared current notes")
		}
		switch transition.Target {
		case OwnershipTargetNote:
			if transition.Note == nil {
				return nil, fmt.Errorf("note ownership transition for %q requires source state", path)
			}
			if err := validateNoteSourceState(*transition.Note); err != nil {
				return nil, fmt.Errorf("note ownership transition for %q: %w", path, err)
			}
		case OwnershipTargetCode, OwnershipTargetUnowned:
			if transition.Note != nil {
				return nil, fmt.Errorf("%s ownership transition for %q must not include note source state", transition.Target, path)
			}
		default:
			return nil, fmt.Errorf("ownership transition for %q has unsupported target %q", path, transition.Target)
		}
		out = append(out, transition)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func normalizeOwnershipPath(raw string) (string, error) {
	path, err := paths.CleanRelPath(raw)
	if err != nil {
		return "", fmt.Errorf("ownership transition path %q: %w", raw, err)
	}
	if path == "" {
		return "", fmt.Errorf("ownership transition path must be vault-relative: %q", raw)
	}
	return path.String(), nil
}

func validateNoteSourceState(state NoteSourceState) error {
	if strings.TrimSpace(state.FormatID) == "" {
		return fmt.Errorf("format ID is required")
	}
	if strings.TrimSpace(state.ContentHash) == "" && state.Status != NoteProjectionStatusFatal {
		return fmt.Errorf("content hash is required unless the source is fatally unreadable")
	}
	if state.Mtime < 0 || state.Size < 0 || state.ObservedAt < 0 {
		return fmt.Errorf("filesystem freshness values must not be negative")
	}
	if strings.TrimSpace(state.ProviderVersion) == "" || strings.TrimSpace(state.ProjectionVersion) == "" {
		return fmt.Errorf("provider and projection versions are required")
	}
	_, err := normalizeNoteProjectionState(state.projectionState(), state.ContentHash, state.ObservedAt)
	return err
}

func ownershipNoteSourceRow(path string, source NoteSourceState) NoteMetadataRow {
	return NoteMetadataRow{
		Path:        path,
		Title:       source.Title,
		ContentHash: source.ContentHash,
		Mtime:       source.Mtime,
		Size:        source.Size,
		FormatID:    source.FormatID,
		Projection:  source.projectionState(),
	}
}

func (source NoteSourceState) projectionState() NoteProjectionState {
	return NoteProjectionState{
		ProviderVersion:   source.ProviderVersion,
		ProjectionVersion: source.ProjectionVersion,
		SourceContentHash: source.ContentHash,
		Status:            source.Status,
		DiagnosticCode:    source.DiagnosticCode,
		DiagnosticDetail:  source.DiagnosticDetail,
		UpdatedAt:         source.ObservedAt,
	}
}

func upsertOwnershipNoteSourcesTx(ctx context.Context, tx *sql.Tx, rows []NoteMetadataRow) error {
	if len(rows) == 0 {
		return nil
	}
	// Metadata snapshots use one load time. A transition batch can combine
	// observations from different times, including the zero timestamp.
	loadedAt := rows[0].Projection.UpdatedAt
	ids, err := upsertMetadataNotes(ctx, tx, rows, loadedAt)
	if err != nil {
		return err
	}
	if err := upsertNoteProjectionStates(ctx, tx, ids, rows, 0); err != nil {
		return err
	}
	var corrections [][]any
	for _, row := range rows {
		if row.Projection.UpdatedAt != loadedAt {
			corrections = append(corrections, []any{ids[row.Path], row.Projection.UpdatedAt})
		}
	}
	return execValuesBatch(ctx, tx, `WITH observed(id, stamp) AS (VALUES`, corrections, 2,
		`) UPDATE notes SET indexed_at = observed.stamp FROM observed WHERE notes.id = observed.id`)
}

func (s *Store) deleteCodeOwnedArtifactsForPathsTx(ctx context.Context, tx *sql.Tx, paths []string) error {
	anchorIDs, rowIDs, err := intelOwnerIDsByPathsTx(ctx, tx, paths, `SELECT anchor_id, id FROM intel_code_anchors WHERE path IN (%s)`)
	if err != nil {
		return err
	}
	if err := deleteDocLinksToAnchorIDsTx(ctx, tx, anchorIDs); err != nil {
		return err
	}
	if err := deleteGraphAnchorScoresTx(ctx, tx, anchorIDs); err != nil {
		return err
	}
	holders, args := placeholders(paths)
	for _, statement := range []string{
		`DELETE FROM super_edges WHERE child_fqn IN (SELECT fqn FROM symbols WHERE file IN (%s))`,
		`DELETE FROM annotations WHERE owner_fqn IN (SELECT fqn FROM symbols WHERE file IN (%s))`,
		`DELETE FROM anchor_scopes WHERE symbol_fqn IN (SELECT fqn FROM symbols WHERE file IN (%s))`,
		`DELETE FROM anchor_scopes WHERE call_file IN (%s)`,
		`DELETE FROM symbols WHERE file IN (%s)`,
		`DELETE FROM files WHERE path IN (%s)`,
		`DELETE FROM code_ref_files WHERE path IN (%s)`,
	} {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(statement, holders), args...); err != nil {
			return err
		}
	}
	if err := s.deleteIntelOwnerArtifactsTx(ctx, tx, "anchor", anchorIDs, rowIDs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM intel_code_anchors WHERE path IN (`+holders+`)`, args...); err != nil {
		return err
	}
	return s.deleteRationaleByPathsTx(ctx, tx, paths)
}

func (s *Store) deleteNoteOwnedArtifactsForPathsTx(ctx context.Context, tx *sql.Tx, paths []string) ([]int64, error) {
	affectedAnchorIDs, err := ownershipNoteAnchorIDsByPathsTx(ctx, tx, paths)
	if err != nil {
		return nil, err
	}
	if err := s.replaceNoteRegionFTSPathsTx(ctx, tx, nil, paths, nil, nil); err != nil {
		return nil, err
	}
	if err := deleteMetadataRowsForPaths(ctx, tx, paths, true); err != nil {
		return nil, err
	}
	if err := deleteOrphanedOwnershipAnchorsTx(ctx, tx, affectedAnchorIDs); err != nil {
		return nil, err
	}
	return affectedAnchorIDs, nil
}

func (s *Store) deleteOwnershipOntologyForPathsTx(ctx context.Context, tx *sql.Tx, paths []string) error {
	nodeRowIDs, err := selectOntologyNodeRowIDsByPathsTx(ctx, tx, paths)
	if err != nil {
		return err
	}
	if err := s.deleteIntelEdgesByRowIDsTx(ctx, tx, "ontology_node", nodeRowIDs); err != nil {
		return err
	}
	if err := deleteOntologyNodeFieldValuesForPathsTx(ctx, tx, paths); err != nil {
		return err
	}
	if err := deleteOntologyNodeLinkDependenciesForPathsTx(ctx, tx, paths); err != nil {
		return err
	}
	if err := deleteOntologyRecordFTSForPathsTx(ctx, tx, paths); err != nil {
		return err
	}
	if err := deleteStaleOntologyNodesForPathsTx(ctx, tx, paths, nil, false); err != nil {
		return err
	}
	return deleteOntologyForPathsTx(ctx, tx, paths, true)
}
