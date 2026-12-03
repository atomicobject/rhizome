package indexcore

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
)

func (d Discovery) inPlaceCandidate(request Request, plan noteownership.TransitionPlan) string {
	if d.FullDiscovery || request.ForceOntology {
		return ""
	}
	// An editor save also reports its vanished temporary file. Discovery
	// includes it as a candidate only if it previously had an owner.
	candidates := d.Snapshot.Candidates()
	if len(candidates) != 1 {
		return ""
	}
	candidate := candidates[0]
	if candidate.Owner != notediscovery.Note || candidate.PreviousOwner != notediscovery.Note ||
		candidate.Provider != noteownership.MarkdownFormatID {
		return ""
	}
	if _, ok := plan.Source(paths.NotePath(candidate.Path)); !ok {
		return ""
	}
	return candidate.Path.String()
}

func prepareInPlaceNoteRefresh(ctx context.Context, request Request, store *sqlite.Store, baseline notemeta.PublishedBaseline, preparation notemeta.PublishedMetadataPreparation, path string) (*notemeta.MetadataDelta, sqlite.OwnershipTransition, error) {
	transitions, err := preparation.OwnershipTransitions(time.Now().Unix())
	if err != nil {
		return nil, sqlite.OwnershipTransition{}, err
	}
	if len(transitions) != 1 || transitions[0].Path != path || transitions[0].Note.Status != sqlite.NoteProjectionStatusCurrent {
		return nil, sqlite.OwnershipTransition{}, nil
	}
	transition := transitions[0]
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{path})
	if err != nil {
		return nil, transition, err
	}
	prior := rows[path]
	if prior.Projection.Status != sqlite.NoteProjectionStatusCurrent || prior.ContentHash != prior.Projection.SourceContentHash ||
		prior.FormatID != transition.Note.FormatID || prior.Projection.ProviderVersion != transition.Note.ProviderVersion ||
		prior.Projection.ProjectionVersion != transition.Note.ProjectionVersion {
		return nil, transition, nil
	}
	delta, full, err := request.NoteMetadata.BuildPublishedPathMetadataDeltaFromPreparation(ctx, request.VaultDefinition, store, baseline, preparation, nil)
	if err != nil || full || delta == nil || len(delta.Notes) != 1 || delta.Notes[0].Path != path {
		return nil, transition, err
	}
	stable, err := stableNoteLinkTopology(ctx, store, path, delta)
	if err != nil || !stable {
		return nil, transition, err
	}
	// Captured incoming edges are for the retire-and-restore path. This
	// refresh only replaces the edited note's own metadata link rows.
	delta.WikilinkEdges = slices.DeleteFunc(delta.WikilinkEdges, func(row sqlite.GraphDocEdgeRow) bool {
		return row.SrcPath != path
	})
	transition.RefreshInPlace = true
	return delta, transition, nil
}

func stableNoteLinkTopology(ctx context.Context, store *sqlite.Store, path string, delta *notemeta.MetadataDelta) (bool, error) {
	targets, err := store.CurrentNoteFragmentTargets(ctx, []string{path}, "", "")
	if err != nil {
		return false, err
	}
	if !maps.Equal(fragmentCounts(targets), fragmentCounts(delta.FragmentTargets)) {
		return false, nil
	}
	oldLinks, err := store.GraphDocNoteEdgesBySources(ctx, []string{path})
	if err != nil {
		return false, err
	}
	oldDestinations := make(map[string]bool, len(oldLinks))
	for _, edge := range oldLinks {
		oldDestinations[edge.DstPath] = true
	}
	newDestinations := make(map[string]bool, len(oldLinks))
	for _, edge := range delta.WikilinkEdges {
		if edge.SrcPath == path && edge.Kind == sqlite.GraphDocEdgeKindWikilink {
			newDestinations[edge.DstPath] = true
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
