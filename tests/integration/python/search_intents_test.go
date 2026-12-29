//go:build integration
// +build integration

package integration

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
	searchplanner "github.com/atomicobject/rhizome/pkg/search/planner"
	"github.com/atomicobject/rhizome/pkg/search/semantic"
	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

func TestSearchIntents_P3(t *testing.T) {
	ctx := context.Background()
	ws := fixture.NewWorkspace(t)
	ws.IndexCodeAnchors(t, ctx)

	store, err := codeanchorsqlite.Open(ws.DBPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	searcher := &semantic.Searcher{IntelStore: store}
	planner := searchplanner.Planner{
		Deps: searchplanner.Deps{
			Semantic:   searcher,
			IntelStore: store,
			VaultPath:  ws.VaultRoot,
			VaultDef:   ws.VaultDef,
			NoteReader: ws.NoteMgr,
		},
		Options: searchplanner.Options{
			EnableVector: false,
			EnableIntel:  true,
			EnableGraph:  false,
			EnableRefs:   true,
			MaxPerOwner:  1,
		},
	}

	anchors, err := store.IntelAnchorsBySymbol(ctx, "push_updates", 5)
	require.NoError(t, err)
	require.NotEmpty(t, anchors)
	defID := anchors[0].AnchorID
	require.NotEmpty(t, defID)

	t.Run("go_to_def_top1", func(t *testing.T) {
		spec := search.QuerySpec{
			Text:   "push_updates",
			Intent: search.IntentGoToDef,
			Limits: search.Limits{Total: 5},
		}
		plan, err := planner.Plan(ctx, spec)
		require.NoError(t, err)

		svc := &plan
		resp, err := svc.Search(ctx, spec)
		require.NoError(t, err)
		require.NotEmpty(t, resp.Results)
		require.Equal(t, defID, resp.Results[0].AnchorID)
	})

	t.Run("find_usages_top5", func(t *testing.T) {
		spec := search.QuerySpec{
			Text:   "push_updates",
			Intent: search.IntentFindUsages,
			Limits: search.Limits{Total: 5},
		}
		paths := searchPaths(t, ctx, &planner, spec)
		require.Contains(t, paths, "src/todoapp/services/tasks.py")
		require.Contains(t, paths, "scripts/worker.py")
	})

	t.Run("tests_for_code_top5", func(t *testing.T) {
		spec := search.QuerySpec{
			Seeds:  []knowledge.Handle{knowledge.FileHandle("src/todoapp/services/tasks.py")},
			Intent: search.IntentTestsForCode,
			Limits: search.Limits{Total: 5},
		}
		paths := searchPaths(t, ctx, &planner, spec)
		require.Contains(t, paths, "src/todoapp/services/tasks_test.py", "expected tests_for_code to return tasks_test.py")
	})

	t.Run("callers_top5", func(t *testing.T) {
		spec := search.QuerySpec{
			Text:   "push_updates",
			Intent: search.IntentCallers,
			Limits: search.Limits{Total: 5},
		}
		paths := searchPaths(t, ctx, &planner, spec)
		require.Contains(t, paths, "src/todoapp/services/tasks.py")
		require.Contains(t, paths, "scripts/worker.py")
	})

	t.Run("callees_top5", func(t *testing.T) {
		spec := search.QuerySpec{
			Text:   "add_task",
			Intent: search.IntentCallees,
			Limits: search.Limits{Total: 5},
		}
		paths := searchPaths(t, ctx, &planner, spec)
		require.Contains(t, paths, "src/todoapp/services/sync.py")
	})
}

func searchPaths(t *testing.T, ctx context.Context, planner *searchplanner.Planner, spec search.QuerySpec) map[string]struct{} {
	t.Helper()
	plan, err := planner.Plan(ctx, spec)
	require.NoError(t, err)
	resp, err := plan.Search(ctx, spec)
	require.NoError(t, err)
	require.NotEmpty(t, resp.Results)

	prefix := filepath.ToSlash(planner.Deps.VaultPath) + "/"
	paths := map[string]struct{}{}
	for _, result := range resp.Results {
		paths[strings.TrimPrefix(filepath.ToSlash(result.Path), prefix)] = struct{}{}
	}
	return paths
}
