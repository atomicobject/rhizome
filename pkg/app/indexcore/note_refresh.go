package indexcore

import (
	"context"
	"maps"
	"slices"
	"sort"
	"time"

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
	stable, err := stableNoteLinkTopologyBatch(ctx, store, candidatePaths, delta)
	if err != nil || !stable {
		return nil, nil, err
	}
	for i := range transitions {
		transitions[i].RefreshInPlace = true
	}
	return delta, transitions, nil
}

func stableNoteLinkTopologyBatch(ctx context.Context, store *sqlite.Store, candidatePaths []string, delta *notemeta.MetadataDelta) (bool, error) {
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
