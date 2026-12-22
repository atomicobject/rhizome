package store

import (
	"context"
	"database/sql"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func TestAliasRetirementDurablyInvalidatesOnlyDependentOntologyState(t *testing.T) {
	t.Parallel()

	for _, operation := range []string{"replace aliases", "delete metadata", "retire owner", "rollback"} {
		t.Run(operation, func(t *testing.T) {
			ctx := t.Context()
			path := currentSchemaTestDBPath(t, "index.sqlite")
			store, err := Open(path)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			state := NoteMetadataState{NotesHash: "before", RawNotesHash: "before", LoadedAt: 1, Ready: true}
			target := NoteMetadataRow{Path: "people/b.md", ContentHash: "before"}
			require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
				State: state, Notes: []NoteMetadataRow{target, {Path: "tasks/linked.md"}, {Path: "tasks/independent.md"}},
				PropertyValues: []NotePropertyValueRow{{NotePath: target.Path, PropertyName: "aliases", Source: NotePropertySourceFrontmatter, ValueText: "SHARED", ValueNorm: "shared", ValueKind: NotePropertyValueString}},
			}))
			require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{
				NoteStates: []OntologyNoteStateRow{{NotePath: "tasks/linked.md", InputFingerprint: "linked"}, {NotePath: "tasks/independent.md", InputFingerprint: "independent"}},
				ReadModels: []readmodel.NodeReadModel{{NotePaths: []string{"tasks/linked.md"}, LinkDependencies: []readmodel.LinkDependencyRow{{SourceNotePath: "tasks/linked.md", NodeID: "linked", FieldName: "assignee", TargetInput: "SHARED", TargetInputNorm: "shared"}}}},
			}))
			delta := NoteMetadataDelta{State: NoteMetadataState{NotesHash: "after", RawNotesHash: "after", LoadedAt: 2, Ready: true}}
			switch operation {
			case "replace aliases", "rollback":
				target.ContentHash = "after"
				delta.Notes = []NoteMetadataRow{target}
				if operation == "rollback" {
					_, err := store.db.ExecContext(ctx, `CREATE TRIGGER reject_alias_update BEFORE UPDATE ON notes BEGIN SELECT RAISE(ABORT, 'injected metadata failure'); END`)
					require.NoError(t, err)
					require.ErrorContains(t, store.ApplyNoteMetadataDelta(ctx, delta), "injected metadata failure")
				} else {
					require.NoError(t, store.ApplyNoteMetadataDelta(ctx, delta))
				}
			case "delete metadata":
				delta.DeletedPaths = []string{target.Path}
				require.NoError(t, store.ApplyNoteMetadataDelta(ctx, delta))
			case "retire owner":
				result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{{Path: target.Path, Target: OwnershipTargetUnowned}})
				require.NoError(t, err)
				require.Equal(t, []string{"tasks/linked.md"}, result.AffectedSourcePaths)
			}
			require.NoError(t, store.Close())
			store, err = Open(path)
			require.NoError(t, err)
			states, err := store.OntologyNoteStatesByPaths(ctx, []string{"tasks/linked.md", "tasks/independent.md"})
			require.NoError(t, err)
			require.Contains(t, states, "tasks/independent.md")
			if operation == "rollback" {
				require.Contains(t, states, "tasks/linked.md")
			} else {
				require.NotContains(t, states, "tasks/linked.md")
			}
			// Keep the dependency fact for the next structural plan rather than losing
			// the reason this unchanged source must be reassessed after restart.
			sources, err := store.OntologyNodeLinkDependencySources(ctx, nil, []string{"shared"})
			require.NoError(t, err)
			require.Equal(t, []string{"tasks/linked.md"}, sources)
		})
	}
}

type explainingQueryer struct {
	t     *testing.T
	store *Store
	plans []string
}

func (q *explainingQueryer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	q.plans = append(q.plans, explainQueryPlan(q.t, q.store, query, args))
	return q.store.db.QueryContext(ctx, query, args...)
}

// Every heading or link save asks this, so it must not read the whole table.
func TestOntologyLinkDependencySourcesSeekTheirIndexes(t *testing.T) {
	t.Parallel()
	store, err := Open(currentSchemaTestDBPath(t, "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	queryer := &explainingQueryer{t: t, store: store}
	_, err = ontologyNodeLinkDependencySources(t.Context(), queryer, []string{"a.md", "b.md"}, []string{"a"})
	require.NoError(t, err)
	require.Len(t, queryer.plans, 2)
	require.Contains(t, queryer.plans[0], "SEARCH ontology_node_field_value_dependencies USING COVERING INDEX idx_ontology_node_field_value_dependencies_resolved_target")
	require.Contains(t, queryer.plans[1], "SEARCH ontology_node_field_value_dependencies USING COVERING INDEX idx_ontology_node_field_value_dependencies_target_input")
}
