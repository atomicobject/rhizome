//go:build integration
// +build integration

package integration

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

func TestPython_FileContext(t *testing.T) {
	t.Setenv("RHIZOME_TS_PARSE_TIMEOUT", "15s")
	ctx := context.Background()
	ws := fixture.NewWorkspace(t)
	ws.IndexCodeAnchors(t, ctx)

	if ws.CodeAnchor == nil || !ws.CodeAnchor.HasIndexer(codeanchor.LangPy) {
		t.Skip("Python indexer unavailable in this build")
	}
	tasksPath := ws.CodePath("src/todoapp/services/tasks.py")
	syncPath := ws.CodePath("src/todoapp/services/sync.py")
	workerPath := ws.CodePath("scripts/worker.py")

	for _, path := range []string{syncPath, workerPath, tasksPath} {
		syms, err := ws.CodeAnchor.SymbolsForFile(ctx, path)
		require.NoError(t, err, "symbols for %s", path)
		require.NotEmpty(t, syms, "supported Python parser produced no symbols for %s", path)
	}

	codeRefsByFile := ws.BuildCodeRefs(t, []string{tasksPath, syncPath, workerPath})

	tasksRel := fixture.RelPath(t, ws.CodeRoot, tasksPath)
	require.NotEmpty(t, codeRefsByFile[tasksRel], "expected coderefs for tasks.py to be indexed")

	t.Run("includes_docs_coderefs_and_anchors", func(t *testing.T) {
		fc := ws.FileContext(t, tasksPath, codeRefsByFile)
		require.Equal(t, "code", fc.FileType)
		require.NotEmpty(t, fc.AncestorDocs, "expected nearby CONTEXT.md files")
		require.Contains(t, fc.AncestorDocs[0].Content, "todoapp")

		require.True(t, slices.ContainsFunc(fc.LinkedNotes, func(n actions.LinkedNoteContext) bool {
			return strings.Contains(filepath.ToSlash(n.Path), "notes/task-flow.md")
		}), "expected linked note from coderefs")

		require.True(t, fixture.AnchorMatch(fc.AnchorMatches, "add_task"), "anchor label add_task should be present")
		require.True(t, fixture.AnchorMatch(fc.AnchorMatches, "push_updates"), "function anchor should match push_updates references")
	})

	t.Run("function_anchor_matches_worker_call", func(t *testing.T) {
		fc := ws.FileContext(t, workerPath, codeRefsByFile)
		require.True(t, fixture.AnchorMatchReason(fc.AnchorMatches, "push_updates", "call site matched scope"), "trace should record call-site reason")
	})

	t.Run("annotation_anchor_matches_sync_file", func(t *testing.T) {
		fc := ws.FileContext(t, syncPath, codeRefsByFile)
		require.True(t, fixture.AnchorMatch(fc.AnchorMatches, "instrument"), "sync file should include annotation anchor")
	})
}
