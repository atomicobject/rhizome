package indexcore

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
)

const maxInPlaceRefreshBatch = 64

func (d Discovery) inPlaceCandidates(request Request, plan noteownership.TransitionPlan) []string {
	if d.FullDiscovery || request.ForceOntology {
		return nil
	}
	// An editor save can also report its vanished temporary file. Discovery
	// includes it as a candidate only if it previously had an owner.
	candidates := d.Snapshot.Candidates()
	if len(candidates) == 0 || len(candidates) > maxInPlaceRefreshBatch {
		return nil
	}
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Owner != notediscovery.Note || candidate.PreviousOwner != notediscovery.Note ||
			candidate.Provider != noteownership.MarkdownFormatID {
			return nil
		}
		if _, ok := plan.Source(paths.NotePath(candidate.Path)); !ok {
			return nil
		}
		out = append(out, candidate.Path.String())
	}
	sort.Strings(out)
	return out
}

func prepareInPlaceNoteRefreshBatch(ctx context.Context, request Request, store *sqlite.Store, baseline notemeta.PublishedBaseline, preparation notemeta.PublishedMetadataPreparation, candidatePaths []string) (*notemeta.MetadataDelta, []sqlite.OwnershipTransition, error) {
	transitions, err := preparation.OwnershipTransitions(time.Now().Unix())
	if err != nil {
		return nil, nil, err
	}
	if len(transitions) != len(candidatePaths) {
		return nil, nil, nil
	}
	for i, t := range transitions {
		if t.Path != candidatePaths[i] || t.Note == nil || t.Note.Status != sqlite.NoteProjectionStatusCurrent {
			return nil, nil, nil
		}
	}
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, candidatePaths)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range transitions {
		prior, ok := rows[t.Path]
		if !ok || prior.Projection.Status != sqlite.NoteProjectionStatusCurrent || prior.ContentHash != prior.Projection.SourceContentHash ||
			prior.FormatID != t.Note.FormatID || prior.Projection.ProviderVersion != t.Note.ProviderVersion ||
			prior.Projection.ProjectionVersion != t.Note.ProjectionVersion {
			return nil, nil, nil
		}
	}
	delta, full, err := request.NoteMetadata.BuildPublishedInPlaceMetadataDeltaFromPreparation(ctx, request.VaultDefinition, store, baseline, preparation)
	if err != nil || full || delta == nil || len(delta.Notes) != len(candidatePaths) || len(delta.DeletedPaths) > 0 {
		return nil, nil, err
	}
	deltaPaths := make([]string, len(delta.Notes))
	for i, n := range delta.Notes {
		deltaPaths[i] = n.Path
	}
	sort.Strings(deltaPaths)
	if !slices.Equal(deltaPaths, candidatePaths) {
		return nil, nil, nil
	}
	stable, err := KeepsNoteLinkTopology(ctx, store, candidatePaths, delta)
	if err != nil || !stable {
		return nil, nil, err
	}
	for i := range transitions {
		transitions[i].RefreshInPlace = true
	}
	return delta, transitions, nil
}

// KeepsNoteLinkTopology reports whether delta leaves each candidate's addressable
// fragments and link destinations as the store has them. Call it before the
// delta is published.
func KeepsNoteLinkTopology(ctx context.Context, store *sqlite.Store, candidatePaths []string, delta *notemeta.MetadataDelta) (bool, error) {
	targets, err := store.CurrentNoteFragmentTargets(ctx, candidatePaths, "", "")
	if err != nil {
		return false, err
	}
	if !maps.Equal(fragmentCounts(targets), fragmentCounts(delta.FragmentTargets)) {
		return false, nil
	}
	oldLinks, err := store.GraphDocNoteEdgesBySources(ctx, candidatePaths)
	if err != nil {
		return false, err
	}
	type edgePair struct{ src, dst string }
	oldDestinations := make(map[edgePair]bool, len(oldLinks))
	for _, edge := range oldLinks {
		oldDestinations[edgePair{edge.SrcPath, edge.DstPath}] = true
	}
	pathSet := make(map[string]struct{}, len(candidatePaths))
	for _, p := range candidatePaths {
		pathSet[p] = struct{}{}
	}
	newDestinations := make(map[edgePair]bool, len(oldLinks))
	for _, edge := range delta.WikilinkEdges {
		if _, ok := pathSet[edge.SrcPath]; ok && edge.Kind == sqlite.GraphDocEdgeKindWikilink {
			newDestinations[edgePair{edge.SrcPath, edge.DstPath}] = true
		}
	}
	return maps.Equal(oldDestinations, newDestinations), nil
}

func fragmentCounts(rows []sqlite.NoteFragmentTargetRow) map[sqlite.NoteFragmentTargetRow]int {
	counts := make(map[sqlite.NoteFragmentTargetRow]int, len(rows))
	for _, row := range rows {
		row.NoteID = 0
		counts[row]++
	}
	return counts
}

// ontologyDeltaDirtyMarker wraps Writer as an ontology.DeltaWriteQueue so any
// ontology-reassessed dependents (or an unexpected ontology rebuild) have their
// DerivedOntology/DerivedGraph dirty tickets recorded write-ahead BEFORE
// SubmitOntologyDelta mutates ontology rows.
type ontologyDeltaDirtyMarker struct {
	store                *sqlite.Store
	writer               Writer
	request              Request
	known                map[string]struct{}
	tickets              map[anchors.DerivedScope]anchors.DerivedWork
	markedOntologyGlobal *bool
	extraChanged         []string
}

func newOntologyDeltaDirtyMarker(
	store *sqlite.Store,
	writer Writer,
	request Request,
	changedPaths, deletedPaths []string,
	tickets map[anchors.DerivedScope]anchors.DerivedWork,
	markedOntologyGlobal *bool,
) *ontologyDeltaDirtyMarker {
	known := make(map[string]struct{}, len(changedPaths)+len(deletedPaths))
	for _, p := range changedPaths {
		known[p] = struct{}{}
	}
	for _, p := range deletedPaths {
		known[p] = struct{}{}
	}
	return &ontologyDeltaDirtyMarker{
		store:                store,
		writer:               writer,
		request:              request,
		known:                known,
		tickets:              tickets,
		markedOntologyGlobal: markedOntologyGlobal,
	}
}

func isEmptySchemaResetDelta(delta sqlite.OntologyDelta) bool {
	return delta.SchemaState == nil &&
		len(delta.ReadModels) == 0 &&
		len(delta.Assessments) == 0 &&
		len(delta.NoteStates) == 0 &&
		len(delta.NoteTypes) == 0 &&
		len(delta.Edges) == 0 &&
		len(delta.TypePolicies) == 0 &&
		len(delta.ReplacePaths) == 0 &&
		len(delta.DeletePaths) == 0
}

func (m *ontologyDeltaDirtyMarker) SubmitOntologyDelta(ctx context.Context, delta sqlite.OntologyDelta) error {
	fullReplace := delta.FullRebuild
	if !fullReplace {
		for _, rm := range delta.ReadModels {
			if rm.FullReplace {
				fullReplace = true
				break
			}
		}
	}
	if fullReplace {
		promoteGlobal := true
		if isEmptySchemaResetDelta(delta) && m.store != nil {
			state, err := m.store.GetOntologySchemaState(ctx)
			if err != nil {
				return fmt.Errorf("read ontology schema state before reset: %w", err)
			}
			promoteGlobal = state.Ready || state.LoadedAt != 0 || strings.TrimSpace(state.SchemaHash) != ""
		}
		if promoteGlobal && !*m.markedOntologyGlobal {
			scopes := []anchors.DerivedScope{{Kind: anchors.DerivedOntology}}
			if _, ok := m.tickets[anchors.DerivedScope{Kind: anchors.DerivedGraph}]; !ok {
				scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
			}
			work, err := m.writer.SubmitDerivedDirty(ctx, scopes)
			if err != nil {
				return fmt.Errorf("mark rebuilt ontology derived obligations: %w", err)
			}
			for _, w := range work {
				m.tickets[w.DerivedScope] = w
			}
			*m.markedOntologyGlobal = true
		}
		return m.writer.SubmitOntologyDelta(ctx, delta)
	}

	var extraChanged, extraDirty []string
	seenDirty := map[string]struct{}{}
	addDirty := func(p string) {
		if p == "" {
			return
		}
		if _, ok := m.known[p]; ok {
			return
		}
		if _, dup := seenDirty[p]; dup {
			return
		}
		seenDirty[p] = struct{}{}
		extraDirty = append(extraDirty, p)
	}
	for _, p := range delta.ReplacePaths {
		if p == "" {
			continue
		}
		if _, ok := m.known[p]; !ok {
			extraChanged = append(extraChanged, p)
			addDirty(p)
		}
	}
	for _, p := range delta.DeletePaths {
		addDirty(p)
	}
	for _, rm := range delta.ReadModels {
		for _, p := range rm.NotePaths {
			addDirty(p)
		}
	}
	if len(extraDirty) > 0 && !*m.markedOntologyGlobal {
		sort.Strings(extraDirty)
		scopes := make([]anchors.DerivedScope, 0, len(extraDirty)+1)
		if _, ok := m.tickets[anchors.DerivedScope{Kind: anchors.DerivedGraph}]; !ok {
			scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
		}
		for _, p := range extraDirty {
			scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p})
		}
		work, err := m.writer.SubmitDerivedDirty(ctx, scopes)
		if err != nil {
			return fmt.Errorf("mark dependent ontology derived obligations: %w", err)
		}
		for _, w := range work {
			m.tickets[w.DerivedScope] = w
		}
	}
	if len(extraChanged) > 0 {
		m.extraChanged = mergePaths(m.extraChanged, extraChanged)
	}
	return m.writer.SubmitOntologyDelta(ctx, delta)
}

func (m *ontologyDeltaDirtyMarker) applyChangedPaths(result *Result) {
	if result == nil || m.request.ForceOntology || len(m.extraChanged) == 0 {
		return
	}
	result.Notes.ChangedPaths = mergePaths(result.Notes.ChangedPaths, m.extraChanged)
}
