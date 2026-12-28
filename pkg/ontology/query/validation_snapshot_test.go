package query

import (
	"context"
	"sync/atomic"
	"testing"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

type advancingValidationStore struct {
	*semdb.Store
	first semdb.ValidationStateSnapshot
	reads atomic.Int32
}

func (s *advancingValidationStore) GetValidationStateSnapshot(ctx context.Context) (semdb.ValidationStateSnapshot, error) {
	if s.reads.Add(1) == 1 {
		return s.first, nil
	}
	return s.Store.GetValidationStateSnapshot(ctx)
}

func TestExecute_ValidationSnapshotPerRequest(t *testing.T) {
	env := newQueryTestEnv(t)
	snapshot := semdb.ValidationSnapshot{
		SelectedChecks: []string{"broken_links", "identifiers"}, IssueCount: 1, AffectedNoteCount: 1,
		Checks: []semdb.ValidationCheckSnapshot{
			{Check: "broken_links", Outcome: semdb.ValidationCheckOutcomeCompleted, IssueCount: 1},
			{Check: "identifiers", Outcome: semdb.ValidationCheckOutcomeCompleted},
		},
		Diagnostics: []semdb.ValidationDiagnostic{
			{IssueKey: "broken:1", Check: "broken_links", Code: "broken", AffectedNotePaths: []string{"notes/people/alice.md"}},
		},
	}
	publishQueryValidationSnapshot(t, env.store, snapshot)
	first, err := env.store.GetValidationStateSnapshot(t.Context())
	require.NoError(t, err)
	snapshot.Diagnostics[0].IssueKey = "broken:2"
	publishQueryValidationSnapshot(t, env.store, snapshot)
	store := &advancingValidationStore{Store: env.store, first: first}
	deps := env.deps(nil)
	deps.Store = store

	plain, errs := Prepare(env.execSchema, `{ person(first: 1) { name } }`)
	require.Empty(t, errs)
	require.Empty(t, Execute(t.Context(), deps, env.schema, plain).Errors)
	require.Zero(t, store.reads.Load())

	prepared, errs := Prepare(env.execSchema, `{
		validation { generation publishedGeneration issueCount selectedChecks }
		clean: validation(scopeKind: "note", scopeKey: "b.md") { generation publishedGeneration issueCount checks { issueCount } }
		links: validation(check: "broken-links", scopeKind: "note", scopeKey: "notes/people/alice.md") { generation publishedGeneration issueCount checks { issues { issueKey } } }
		again: validation { generation publishedGeneration issueCount selectedChecks }
		person(first: 1) { issueCount }
	}`)
	require.Empty(t, errs)
	for i, issueKey := range []string{"broken:1", "broken:2"} {
		result := Execute(t.Context(), deps, env.schema, prepared)
		require.Empty(t, result.Errors)
		var generations []any
		for _, key := range []string{"validation", "clean", "links", "again"} {
			root := result.Data[key].(map[string]any)
			generations = append(generations, root["publishedGeneration"])
			require.Equal(t, root["publishedGeneration"], root["generation"], key)
		}
		t.Logf("request %d: total reads=%d generations=%v", i+1, store.reads.Load(), generations)
		want := int(first.Snapshot.Generation) + i
		require.Equal(t, []any{want, want, want, want}, generations)
		require.Equal(t, int32(i+1), store.reads.Load())
		require.Equal(t, []any{map[string]any{"issueCount": 1}}, result.Data["person"])
		require.Equal(t, result.Data["validation"], result.Data["again"])
		require.Equal(t, []any{"broken_links", "identifiers"}, result.Data["validation"].(map[string]any)["selectedChecks"])
		clean := result.Data["clean"].(map[string]any)
		require.Equal(t, 0, clean["issueCount"])
		require.Equal(t, []any{map[string]any{"issueCount": 0}, map[string]any{"issueCount": 0}}, clean["checks"])
		links := result.Data["links"].(map[string]any)
		require.Equal(t, 1, links["issueCount"])
		require.Equal(t, []any{map[string]any{"issues": []any{map[string]any{"issueKey": issueKey}}}}, links["checks"])
	}
}
