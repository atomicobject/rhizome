package ontology

import (
	"context"
	"slices"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

type loadedReadinessInputs struct {
	noteStates         map[string]semdb.OntologyNoteStateRow
	assessmentRows     map[string]semdb.OntologyNoteAssessmentRow
	decodedAssessments map[string]*NoteAssessment
	policiesChanged    bool
	retryDependencies  bool
	rebindHosts        bool
	published          *publishedBinding
	publishedTargets   []publishedRecordTarget
	checkpoint         semdb.OntologyReadinessCheckpoint
	useCheckpoint      bool
}

func loadOntologyReadinessInputs(
	ctx context.Context,
	store *semdb.Store,
	schema *ontoschema.Schema,
	state semdb.OntologySchemaState,
	providerHash string,
	allNotePaths []string,
	changedPaths []string,
	plan *syncPlan,
	tryLocalEdit bool,
	rebindHosts bool,
	records *recordBinding,
	published *publishedBinding,
	opts SyncOptions,
) (loadedReadinessInputs, error) {
	out := loadedReadinessInputs{
		rebindHosts: rebindHosts,
		published:   published,
	}
	checkpoint, err := store.GetOntologyReadinessCheckpoint(ctx, providerHash)
	if err != nil {
		return out, err
	}
	useCheckpoint := checkpoint.Valid &&
		checkpoint.SchemaState.SchemaHash == schema.Hash &&
		checkpoint.SchemaState.MaterializationVersion == OntologyMaterializationVersion &&
		checkpoint.SchemaState.NotesHash == state.NotesHash &&
		checkpoint.SchemaState.LoadedAt == state.LoadedAt &&
		checkpoint.SchemaState.ErrorJSON == state.ErrorJSON
	out.checkpoint = checkpoint
	out.useCheckpoint = useCheckpoint

	var snapshot semdb.OntologyReadinessSnapshot
	var checkNotePaths []string
	var pendingDeleted []string
	if useCheckpoint {
		pendingPaths := checkpoint.PendingPaths()
		allSet := make(map[string]struct{}, len(allNotePaths))
		for _, p := range allNotePaths {
			allSet[p] = struct{}{}
		}
		for _, p := range pendingPaths {
			if _, ok := allSet[p]; !ok && checkpoint.Pending[p].WasProjectable {
				pendingDeleted = append(pendingDeleted, p)
			}
		}
		checkPaths := normalizeStringSet(append(append(append([]string(nil), pendingPaths...), plan.LoadPaths...), plan.DeletePaths...))
		snapshot, err = store.OntologyReadinessSnapshotForPaths(ctx, checkPaths)
		if err != nil {
			return out, err
		}
		checkNotePaths = retainPaths(checkPaths, allNotePaths)
	} else {
		snapshot, err = store.OntologyReadinessSnapshot(ctx)
		if err != nil {
			return out, err
		}
		checkNotePaths = allNotePaths
	}
	out.policiesChanged = !ontologyPoliciesMatch(schema, snapshot.TypePolicies)
	out.noteStates, out.assessmentRows = snapshot.NoteStates, snapshot.Assessments
	incompletePaths, decoded := incompleteOntologyPaths(checkNotePaths, snapshot, schema.Hash)
	out.decodedAssessments = decoded
	orphanPaths := orphanedOntologyPaths(allNotePaths, snapshot)
	if tryLocalEdit && (!slices.Equal(incompletePaths, changedPaths) || len(orphanPaths) > 0 || len(pendingDeleted) > 0 ||
		(records != nil && published != nil && records.missingTargetRoot(plan.LoadPaths, changedPaths, incompletePaths, snapshot.NoteTypes, published.known))) {
		out.retryDependencies = true
		return out, nil
	}

	if !tryLocalEdit {
		if len(pendingDeleted) > 0 {
			cleanup, err := planOntologySync(ctx, store, nil, pendingDeleted)
			if err != nil {
				return out, err
			}
			mergeSyncPlan(plan, cleanup)
			// An already-deleted pending note may have been a RECORD target;
			// fail closed and rebind the host source set.
			if records != nil {
				out.rebindHosts = true
			}
		}
		if len(incompletePaths) > 0 {
			extraIncomplete := contentChangedIncompletePaths(changedPaths, incompletePaths, snapshot.Metadata, decoded, snapshot.Assessments)
			if len(extraIncomplete) > 0 {
				extraPlan, err := planOntologySync(ctx, store, extraIncomplete, nil)
				if err != nil {
					return out, err
				}
				mergeSyncPlan(plan, extraPlan)
			}
		}
	}

	promoteIncompleteOntologyPaths(plan, incompletePaths)
	if len(orphanPaths) > 0 {
		cleanup, err := planOntologySync(ctx, store, nil, orphanPaths)
		if err != nil {
			return out, err
		}
		mergeSyncPlan(plan, cleanup)
	}
	plan.LoadPaths = retainPaths(plan.LoadPaths, allNotePaths)
	if records != nil && !out.rebindHosts && !tryLocalEdit {
		if out.rebindHosts, out.published, err = records.rebindFor(ctx, store, changedPaths, plan.LoadPaths, plan.DeletePaths, incompletePaths, snapshot.NoteTypes, opts.RetiredRoots); err != nil {
			return out, err
		}
	}
	// Hosts bind as one source set against every reference target.
	// Targets outside this sync bind from their published roots.
	if records != nil && out.rebindHosts {
		targets, broken, err := records.publishedTargets(ctx, store, nil)
		if err != nil {
			return out, err
		}
		out.publishedTargets = retainPublishedTargets(targets, allNotePaths)
		records.expand(plan, allNotePaths, out.publishedTargets, retainPaths(broken, allNotePaths))
	}
	if useCheckpoint {
		if err := backfillMissingScopedRows(ctx, store, plan.LoadPaths, out.noteStates, out.assessmentRows); err != nil {
			return out, err
		}
	}
	return out, nil
}

func mergeSyncPlan(dst, src *syncPlan) {
	if dst == nil || src == nil {
		return
	}
	dst.LoadPaths = normalizeStringSet(append(dst.LoadPaths, src.LoadPaths...))
	dst.ReplacePaths = normalizeStringSet(append(dst.ReplacePaths, src.ReplacePaths...))
	dst.DeletePaths = normalizeStringSet(append(dst.DeletePaths, src.DeletePaths...))
	if len(src.ForcePaths) > 0 {
		if dst.ForcePaths == nil {
			dst.ForcePaths = make(map[string]struct{}, len(src.ForcePaths))
		}
		for p := range src.ForcePaths {
			dst.ForcePaths[p] = struct{}{}
		}
	}
}

// contentChangedIncompletePaths selects incomplete paths outside changedPaths
// whose source content changed since their last stored assessment (or that lack
// a decodable assessment). Pure derived-row damage keeps SourceContentHash
// equal to metadata ContentHash and repairs in place without widening to
// neighbors, whereas an interrupted content/type edit expands link dependents
// under both checkpoint and full-fallback recovery.
func contentChangedIncompletePaths(
	changedPaths []string,
	incompletePaths []string,
	metadata []semdb.NoteMetadataRow,
	decoded map[string]*NoteAssessment,
	assessments map[string]semdb.OntologyNoteAssessmentRow,
) []string {
	changedSet := make(map[string]struct{}, len(changedPaths))
	for _, p := range changedPaths {
		changedSet[p] = struct{}{}
	}
	metaByPath := make(map[string]semdb.NoteMetadataRow, len(metadata))
	for _, row := range metadata {
		metaByPath[row.Path] = row
	}
	var extra []string
	for _, p := range incompletePaths {
		if _, ok := changedSet[p]; ok {
			continue
		}
		parsed := decoded[p]
		if parsed == nil {
			if row, ok := assessments[p]; ok && strings.TrimSpace(row.AssessmentJSON) != "" {
				parsed, _ = AssessmentFromJSON(row.AssessmentJSON)
			}
		}
		if parsed == nil || parsed.SourceContentHash == "" || parsed.SourceContentHash != metaByPath[p].ContentHash {
			extra = append(extra, p)
		}
	}
	return extra
}

func backfillMissingScopedRows(
	ctx context.Context,
	store *semdb.Store,
	loadPaths []string,
	noteStates map[string]semdb.OntologyNoteStateRow,
	assessmentRows map[string]semdb.OntologyNoteAssessmentRow,
) error {
	var missingStates, missingAssessments []string
	for _, p := range loadPaths {
		if _, ok := noteStates[p]; !ok {
			missingStates = append(missingStates, p)
		}
		if _, ok := assessmentRows[p]; !ok {
			missingAssessments = append(missingAssessments, p)
		}
	}
	if len(missingStates) > 0 {
		extra, err := store.OntologyNoteStatesByPaths(ctx, missingStates)
		if err != nil {
			return err
		}
		for k, v := range extra {
			noteStates[k] = v
		}
	}
	if len(missingAssessments) > 0 {
		extra, err := store.OntologyAssessmentsByPaths(ctx, missingAssessments)
		if err != nil {
			return err
		}
		for k, v := range extra {
			assessmentRows[k] = v
		}
	}
	return nil
}

func mergeSyncOntologyIssues(
	ctx context.Context,
	store *semdb.Store,
	allNotePaths []string,
	useCheckpoint bool,
	checkpoint semdb.OntologyReadinessCheckpoint,
	assessmentRows map[string]semdb.OntologyNoteAssessmentRow,
	decodedAssessments map[string]*NoteAssessment,
	replacePaths map[string]struct{},
	deletePaths []string,
	rebuilt []ValidationIssue,
	fullRebuild bool,
) ([]ValidationIssue, error) {
	if !fullRebuild && useCheckpoint {
		merged, ok, err := mergeIncrementalOntologyIssues(checkpoint, assessmentRows, decodedAssessments, replacePaths, deletePaths, rebuilt)
		if err != nil {
			return nil, err
		}
		if ok {
			return merged, nil
		}
		fullAssessments, err := store.OntologyAssessmentsByPaths(ctx, allNotePaths)
		if err != nil {
			return nil, err
		}
		return mergeCurrentOntologyIssues(allNotePaths, fullAssessments, decodedAssessments, replacePaths, rebuilt, fullRebuild)
	}
	return mergeCurrentOntologyIssues(allNotePaths, assessmentRows, decodedAssessments, replacePaths, rebuilt, fullRebuild)
}
