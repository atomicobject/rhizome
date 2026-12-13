package indexcore

import (
	"context"
	"slices"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
)

// Defer version-only observations until the projector confirms the note is
// current. Keep the submitted transition across dependency rediscovery so a
// second observation cannot retire the preserved rows.
type projectionUpgrades map[string]sqlite.OwnershipTransition

func (d Discovery) projectionUpgrades(ctx context.Context, store *sqlite.Store, plan noteownership.TransitionPlan, transitions []sqlite.OwnershipTransition, fullScope bool) (projectionUpgrades, error) {
	state := d.baseline.State()
	// Eligible checks the new provider versions, so genuine upgrades require
	// full metadata publication even when the previous snapshot was ready.
	if d.Recovery || anchors.IsForceReindex(ctx) || !state.Ready || state.LoadedAt <= 0 || state.RawNotesHash == "" || state.NotesHash == "" {
		return nil, nil
	}
	if !d.baseline.Eligible() && !(d.FullDiscovery && fullScope) {
		return nil, nil
	}
	upgrades := projectionUpgrades{}
	var candidates []string
	for _, t := range transitions {
		if t.Note == nil || t.Note.Status != sqlite.NoteProjectionStatusStale {
			continue
		}
		if _, ok := plan.Source(paths.NotePath(t.Path)); !ok {
			continue
		}
		row, ok := d.baseline.Row(t.Path)
		if !ok || row.Projection.Status != sqlite.NoteProjectionStatusCurrent ||
			row.FormatID != t.Note.FormatID || row.ContentHash == "" || row.ContentHash != t.Note.ContentHash ||
			row.Projection.SourceContentHash != row.ContentHash ||
			(row.Projection.ProviderVersion == t.Note.ProviderVersion && row.Projection.ProjectionVersion == t.Note.ProjectionVersion) {
			continue
		}
		candidates = append(candidates, t.Path)
		upgrades[t.Path] = t
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	// Discovery rejects conflicts with files, but non-anchor code owners
	// are recorded separately.
	refs, err := store.CodeRefFilesByPaths(ctx, candidates)
	if err != nil {
		return nil, err
	}
	for path := range refs {
		delete(upgrades, path)
	}
	return upgrades, nil
}

func (u projectionUpgrades) observations(transitions []sqlite.OwnershipTransition) []sqlite.OwnershipTransition {
	if len(u) == 0 {
		return transitions
	}
	return slices.DeleteFunc(transitions, func(t sqlite.OwnershipTransition) bool {
		prior, ok := u[t.Path]
		if !ok {
			return false
		}
		if t.Note == nil || t.Note.Status != sqlite.NoteProjectionStatusStale || t.Note.ContentHash != prior.Note.ContentHash || t.Note.FormatID != prior.Note.FormatID {
			delete(u, t.Path)
			return false
		}
		return true
	})
}

func (u projectionUpgrades) prepared(transitions []sqlite.OwnershipTransition) []sqlite.OwnershipTransition {
	if len(u) == 0 {
		return transitions
	}
	out := transitions[:0]
	for _, t := range transitions {
		prior, ok := u[t.Path]
		if ok && t.Note != nil && t.Note.Status == sqlite.NoteProjectionStatusCurrent {
			if prior.UpgradeProjectionInPlace {
				continue
			}
			t.UpgradeProjectionInPlace = true
			u[t.Path] = t
		} else {
			delete(u, t.Path)
		}
		out = append(out, t)
	}
	// Stale projections have no prepared transition. Restore their ordinary
	// discovery observation so ownership retires the previous artifacts.
	for path, t := range u {
		if !t.UpgradeProjectionInPlace {
			out = append(out, t)
			delete(u, path)
		}
	}
	return out
}
