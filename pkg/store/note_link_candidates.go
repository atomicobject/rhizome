package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// StoredNoteLinkCandidatePaths returns complete path candidate sets. The
// shared note resolver owns exact spelling, alias precedence and ambiguity.
func (s *Store) StoredNoteLinkCandidatePaths(ctx context.Context, inputs []string) ([]string, error) {
	candidates, _, _, err := s.StoredNoteLinkCandidates(ctx, inputs, nil)
	return candidates, err
}

// StoredNoteLinkCandidates returns every indexed note the shared note resolver
// could select for pathInputs by path or base name, or for aliasInputs by
// frontmatter alias, plus the matching aliases by note path. The sets are
// complete per input, so ambiguity survives. ready is false when the index has
// no published notes and callers must use their full inventory instead.
func (s *Store) StoredNoteLinkCandidates(ctx context.Context, pathInputs, aliasInputs []string) ([]string, map[string][]string, bool, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	if !state.Ready || state.LoadedAt == 0 {
		return nil, nil, false, nil
	}

	candidates := map[string]struct{}{}
	err = queryInBatches(ctx, s.db, noteLinkPathKeys(pathInputs), sqliteValuesBatchMaxParams/2, func(holders string, batch []any) (string, []any) {
		return noteKeyClaimantsSQL(holders), slices.Concat(batch, batch)
	}, func(rows *sql.Rows) error {
		var notePath string
		if err := rows.Scan(&notePath); err != nil {
			return err
		}
		candidates[notePath] = struct{}{}
		return nil
	})
	if err != nil {
		return nil, nil, false, err
	}

	aliases := map[string][]string{}
	err = queryInBatches(ctx, s.db, noteLinkAliasKeys(aliasInputs), sqliteValuesBatchMaxParams, func(holders string, batch []any) (string, []any) {
		return noteAliasClaimantsSQL(holders), batch
	}, func(rows *sql.Rows) error {
		var notePath, alias string
		if err := rows.Scan(&notePath, &alias); err != nil {
			return err
		}
		candidates[notePath] = struct{}{}
		aliases[notePath] = append(aliases[notePath], alias)
		return nil
	})
	if err != nil {
		return nil, nil, false, err
	}

	if len(candidates) == 0 {
		var indexed bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notes WHERE indexed_at > 0)`).Scan(&indexed); err != nil || !indexed {
			return nil, nil, false, err
		}
	}
	return slices.Sorted(maps.Keys(candidates)), aliases, true, nil
}

func noteKeyClaimantsSQL(holders string) string {
	return `
		SELECT path
		FROM notes INDEXED BY idx_notes_note_key_full
		WHERE indexed_at > 0 AND note_key_full IN (` + holders + `)
		UNION ALL
		SELECT path
		FROM notes INDEXED BY idx_notes_note_key_base
		WHERE indexed_at > 0 AND note_key_base IN (` + holders + `)`
}

func noteAliasClaimantsSQL(holders string) string {
	return fmt.Sprintf(`
		SELECT n.path, v.value_text
		FROM property_keys k
		CROSS JOIN note_property_values v INDEXED BY idx_note_property_values_lookup ON v.property_id = k.property_id
		CROSS JOIN notes n ON n.id = v.note_id
		WHERE n.indexed_at > 0 AND k.property_name = 'aliases' AND v.source = %d AND v.value_kind = %d AND v.value_norm IN (%s)`,
		NotePropertySourceFrontmatter, NotePropertyValueString, holders)
}

// noteLinkPathKeys returns the note_key_full and note_key_base values that can
// claim inputs. An extension may be part of an extensionless dotted name, and
// "#" may be a fragment or, in a decoded Markdown path, part of the name.
func noteLinkPathKeys(inputs []string) []string {
	keys := map[string]struct{}{}
	for _, input := range inputs {
		for _, name := range withAndWithoutFragment(input) {
			canonical := paths.Normalize(name).String()
			for _, key := range []string{paths.LinkKey(canonical), paths.LinkKey(strings.TrimSuffix(canonical, path.Ext(canonical)))} {
				if key != "" {
					keys[key] = struct{}{}
					keys[path.Base(key)] = struct{}{}
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(keys))
}

// noteLinkAliasKeys returns the indexed alias values that can claim inputs.
// Both the raw name and its extensionless stem are queried so the store stays
// format-neutral while NotePathCache enforces exact extension and alias rules.
func noteLinkAliasKeys(inputs []string) []string {
	keys := map[string]struct{}{}
	for _, input := range inputs {
		for _, name := range withAndWithoutFragment(input) {
			for _, candidate := range []string{name, strings.TrimSuffix(name, path.Ext(name))} {
				if key := paths.LinkKey(strings.TrimSpace(candidate)); key != "" {
					keys[key] = struct{}{}
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(keys))
}

func withAndWithoutFragment(input string) []string {
	input = strings.TrimSpace(input)
	name, _, _ := strings.Cut(input, "#")
	return []string{input, name}
}
