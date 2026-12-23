package notemeta

import (
	"context"
	"maps"
	"slices"

	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// Inventory reads the vault's note rows and aliases once and answers whole-vault
// reads from them. Only the holder of the index lock may use one, because no
// other writer can then change the rows. The holder must call Published after
// each metadata delta it commits, and drop the Inventory with the lock.
type Inventory struct {
	Store
	paths   []string
	rows    map[string]semdb.NoteMetadataRow
	aliases map[string][]string
}

func NewInventory(store Store) *Inventory { return &Inventory{Store: store} }

func (s *Inventory) CurrentNoteMetadataPaths(ctx context.Context) ([]string, error) {
	if s.paths == nil {
		paths, err := s.Store.CurrentNoteMetadataPaths(ctx)
		if err != nil {
			return nil, err
		}
		s.paths = paths
	}
	return slices.Clone(s.paths), nil
}

func (s *Inventory) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]MetadataRow, error) {
	if s.rows == nil {
		all, err := s.CurrentNoteMetadataPaths(ctx)
		if err != nil {
			return nil, err
		}
		if s.rows, err = s.Store.CurrentNoteMetadataRowsByPaths(ctx, all); err != nil {
			return nil, err
		}
	}
	out := make(map[string]MetadataRow, len(paths))
	for _, path := range paths {
		if row, ok := s.rows[path]; ok {
			out[path] = row
		}
	}
	return out, nil
}

// CurrentNoteAliases returns a map the caller may change.
func (s *Inventory) CurrentNoteAliases(ctx context.Context) (map[string][]string, error) {
	if s.aliases == nil {
		aliases, err := s.Store.CurrentNoteAliases(ctx)
		if err != nil {
			return nil, err
		}
		s.aliases = aliases
	}
	return maps.Clone(s.aliases), nil
}

// Published brings the inventory up to date with a committed delta. A delta that
// only rewrites known notes with the same aliases reloads their rows. Any other
// delta makes the next read load everything again.
func (s *Inventory) Published(ctx context.Context, delta MetadataDelta) error {
	if !KeepsLinkTargets(delta) || s.rows == nil {
		s.paths, s.rows, s.aliases = nil, nil, nil
		return nil
	}
	if len(delta.Notes) > 0 {
		s.aliases = nil // The same aliases may be listed in another order.
	}
	var changed []string
	for _, row := range delta.Notes {
		changed = append(changed, row.Path)
	}
	for _, touch := range delta.SourceTouches {
		changed = append(changed, touch.Path)
	}
	rows, err := s.Store.CurrentNoteMetadataRowsByPaths(ctx, changed)
	if err != nil {
		return err
	}
	for _, path := range changed {
		row, stored := rows[path]
		if _, known := s.rows[path]; !known || !stored {
			s.paths, s.rows, s.aliases = nil, nil, nil
			return nil
		}
		s.rows[path] = row
	}
	return nil
}

// KeepsLinkTargets reports whether a delta built from the current publication
// leaves every note's path and aliases as they were, so links elsewhere in the
// vault still resolve to the same notes.
func KeepsLinkTargets(delta MetadataDelta) bool {
	return !delta.FullLinkRebuild && len(delta.AffectedLinkKeys) == 0 && len(delta.DeletedPaths) == 0
}
