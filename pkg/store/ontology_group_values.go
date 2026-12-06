package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// OntologyGroupSource names the index rows one grouping key reads.
type OntologyGroupSource string

const (
	// OntologyGroupField reads a field's authored text (value_text).
	OntologyGroupField OntologyGroupSource = "field"
	// OntologyGroupLink reads a link field's resolved target note path.
	OntologyGroupLink OntologyGroupSource = "link"
	// OntologyGroupTags reads the record note's native tags.
	OntologyGroupTags OntologyGroupSource = "tags"
	// OntologyGroupNeighbors reads the record note's ambient edges.
	OntologyGroupNeighbors OntologyGroupSource = "neighbors"
)

// OntologyGroupKey is one grouping key's index read. Neighbors read ambient
// (note-scoped) edges from the record's note with the given provenances
// (body_link, backlink) to notes of DstTypes, as @neighbors lists do.
type OntologyGroupKey struct {
	Source     OntologyGroupSource
	FieldName  string
	Provenance []string
	DstTypes   []string
}

// OntologyGroupValues reads the nodes a plan matches (its Sort, Limit and
// Offset are ignored) and, for each key, the values every matched node
// carries, in one index read per key and without note projection. It returns
// the matched node count and values[key][node], unsorted and possibly
// repeated; blank values are skipped.
func (s *Store) OntologyGroupValues(ctx context.Context, plan readmodel.NodeQueryPlan, keys []OntologyGroupKey) (int, [][][]string, error) {
	typeNames, conditions, args, err := ontologyNodePlanConditions(plan)
	if err != nil || len(typeNames) == 0 {
		return 0, make([][][]string, len(keys)), err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT n.node_id, n.note_path FROM ontology_nodes n WHERE "+strings.Join(conditions, " AND "), args...)
	if err != nil {
		return 0, nil, err
	}
	byNode := map[string]int{}
	byPath := map[string][]int{}
	for rows.Next() {
		var nodeID, notePath string
		if err := rows.Scan(&nodeID, &notePath); err != nil {
			rows.Close()
			return 0, nil, err
		}
		byPath[notePath] = append(byPath[notePath], len(byNode))
		byNode[nodeID] = len(byNode)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, nil, err
	}
	values := make([][][]string, len(keys))
	for k, key := range keys {
		query, keyArgs, byPathRows, err := ontologyGroupKeySQL(typeNames, key)
		if err != nil {
			return 0, nil, err
		}
		values[k] = make([][]string, len(byNode))
		if err := s.scanGroupValues(ctx, query, keyArgs, func(owner, value string) {
			if value == "" {
				return
			}
			if !byPathRows {
				if i, ok := byNode[owner]; ok {
					values[k][i] = append(values[k][i], value)
				}
				return
			}
			for _, i := range byPath[owner] {
				values[k][i] = append(values[k][i], value)
			}
		}); err != nil {
			return 0, nil, err
		}
	}
	return len(byNode), values, nil
}

// ontologyGroupKeySQL selects (owner, value) rows for every node of the plan's
// types; the caller keeps the matched ones. Owners are node IDs for field
// rows and note paths for tag and edge rows.
func ontologyGroupKeySQL(typeNames []string, key OntologyGroupKey) (string, []any, bool, error) {
	types := sqlPlaceholderList(len(typeNames))
	typeArgs := sliceAny(typeNames)
	switch key.Source {
	case OntologyGroupField, OntologyGroupLink:
		column, present := "value_text", "value_norm != ''"
		if key.Source == OntologyGroupLink {
			column, present = "target_note_path", "target_note_path != ''"
		}
		args := append(typeArgs, strings.ToLower(strings.TrimSpace(key.FieldName)))
		return fmt.Sprintf("SELECT node_id, %s FROM ontology_node_field_values WHERE type_name IN (%s) AND field_name = ? AND %s", column, types, present), args, false, nil
	case OntologyGroupTags:
		return fmt.Sprintf(`SELECT n.path, ltrim(t.tag_norm, '#') FROM notes n JOIN note_tags t ON t.note_id = n.id
			WHERE n.indexed_at > 0 AND n.path IN (SELECT note_path FROM ontology_nodes WHERE type_name IN (%s))`, types), typeArgs, true, nil
	case OntologyGroupNeighbors:
		if len(key.Provenance) == 0 || len(key.DstTypes) == 0 {
			return "", nil, false, fmt.Errorf("neighbor grouping requires provenance and target types")
		}
		args := append(typeArgs, sliceAny(key.Provenance)...)
		args = append(args, sliceAny(key.DstTypes)...)
		return fmt.Sprintf(`SELECT e.src_path, e.dst_path FROM ontology_edges e
			WHERE e.src_path IN (SELECT note_path FROM ontology_nodes WHERE type_name IN (%s))
				AND e.src_node_id = '' AND e.structural = 0 AND e.provenance IN (%s) AND e.dst_type IN (%s)`,
			types, sqlPlaceholderList(len(key.Provenance)), sqlPlaceholderList(len(key.DstTypes))), args, true, nil
	default:
		return "", nil, false, fmt.Errorf("unknown group key source %q", key.Source)
	}
}

func (s *Store) scanGroupValues(ctx context.Context, query string, args []any, add func(owner, value string)) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, value string
		if err := rows.Scan(&owner, &value); err != nil {
			return err
		}
		add(owner, strings.TrimSpace(value))
	}
	return rows.Err()
}
