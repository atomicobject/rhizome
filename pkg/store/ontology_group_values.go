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
	// OntologyGroupLink reads the structural edges of an @link field.
	OntologyGroupLink OntologyGroupSource = "link"
	// OntologyGroupRecordReference reads bound @references targets, whose edges are optional.
	OntologyGroupRecordReference OntologyGroupSource = "record_reference"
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

// OntologyGroupNode is one node a plan matched.
type OntologyGroupNode struct {
	NodeID   string
	NotePath string
}

// OntologyGroupNodes reads the nodes a plan matches (its Sort, Limit and
// Offset are ignored) and the plan's type names, in one index read.
func (s *Store) OntologyGroupNodes(ctx context.Context, plan readmodel.NodeQueryPlan) ([]OntologyGroupNode, []string, error) {
	typeNames, conditions, args, err := ontologyNodePlanConditions(plan)
	if err != nil || len(typeNames) == 0 {
		return nil, typeNames, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT n.node_id, n.note_path FROM ontology_nodes n WHERE "+strings.Join(conditions, " AND "), args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var nodes []OntologyGroupNode
	for rows.Next() {
		var node OntologyGroupNode
		if err := rows.Scan(&node.NodeID, &node.NotePath); err != nil {
			return nil, nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, typeNames, rows.Err()
}

// OntologyGroupDateTimes reads a field's canonical datetime values for every
// node of the given types, keyed by node ID, under the row conditions a range
// predicate on the field applies (ontologyFieldPredicateSQL), so callers can
// evaluate several datetime ranges from one read: a node matches a range when
// any of its values does, compared as text like SQLite.
func (s *Store) OntologyGroupDateTimes(ctx context.Context, typeNames []string, fieldName string) (map[string][]string, error) {
	if len(typeNames) == 0 {
		return map[string][]string{}, nil
	}
	args := make([]any, 0, len(typeNames)+1)
	for _, name := range typeNames {
		args = append(args, name)
	}
	args = append(args, strings.ToLower(strings.TrimSpace(fieldName)))
	query := "SELECT node_id, value_datetime FROM ontology_node_field_values WHERE type_name IN (" + strings.TrimSuffix(strings.Repeat("?,", len(typeNames)), ",") + ") AND field_name = ?" +
		" AND source_presence != 'null' AND value_kind != 'object' AND value_kind != 'array' AND value_datetime IS NOT NULL"
	out := map[string][]string{}
	err := s.scanGroupValues(ctx, query, args, func(owner, value string) {
		out[owner] = append(out[owner], value)
	})
	return out, err
}

// OntologyGroupKeyValues reads one key's values for every node of the given
// types, in one index read and without note projection, keyed by node ID for
// field and link keys and by note path for tag and neighbor keys (ByNotePath).
// Values are unsorted and possibly repeated; blank values are skipped.
func (s *Store) OntologyGroupKeyValues(ctx context.Context, typeNames []string, key OntologyGroupKey) (map[string][]string, error) {
	query, args, _, err := ontologyGroupKeySQL(typeNames, key)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	err = s.scanGroupValues(ctx, query, args, func(owner, value string) {
		if value != "" {
			out[owner] = append(out[owner], value)
		}
	})
	return out, err
}

// ByNotePath reports a key whose values belong to a note path (tags and
// neighbors) rather than to a node ID.
func (k OntologyGroupKey) ByNotePath() bool {
	return k.Source == OntologyGroupTags || k.Source == OntologyGroupNeighbors
}

// ontologyGroupKeySQL selects (owner, value) rows for every node of the plan's
// types; the caller keeps the matched ones. Only tags and neighbors use
// note paths as owners.
func ontologyGroupKeySQL(typeNames []string, key OntologyGroupKey) (string, []any, bool, error) {
	types := sqlPlaceholderList(len(typeNames))
	typeArgs := sliceAny(typeNames)
	switch key.Source {
	case OntologyGroupLink:
		return fmt.Sprintf(`SELECT n.node_id, e.dst_path FROM ontology_nodes n
			JOIN ontology_edges e ON e.src_path = n.note_path
				AND e.src_node_id = CASE WHEN n.node_kind = 'NOTE' THEN '' ELSE json_extract(n.node_ref_json, '$.nodeId') END
			WHERE n.type_name IN (%s) AND e.structural = 1 AND e.relation_name = ?
				AND e.provenance = 'field' AND e.dst_node_id = ''`,
			types), append(typeArgs, key.FieldName), false, nil
	case OntologyGroupField, OntologyGroupRecordReference:
		column, present := "value_text", "value_norm != ''"
		if key.Source == OntologyGroupRecordReference {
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
