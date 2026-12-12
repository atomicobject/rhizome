//go:build integration
// +build integration

package integration

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

func TestGo_FileContext(t *testing.T) {
	ctx := context.Background()
	ws := fixture.NewWorkspace(t)
	ws.IndexCodeAnchors(t, ctx)

	goCoderefPath := ws.CodePath("go/app/main.go")
	workerPath := ws.CodePath("go/worker/worker.go")
	todoPath := ws.CodePath("go/todo/todo.go")

	codeRefsByFile := ws.BuildCodeRefs(t, []string{
		goCoderefPath,
		workerPath,
		todoPath,
	})

	goRel := fixture.RelPath(t, ws.CodeRoot, goCoderefPath)

	t.Run("coderefs_are_scanned_from_c_style_comments", func(t *testing.T) {
		refs := codeRefsByFile[goRel]
		require.True(t, fixture.HasCodeRef(refs, "notes/task-flow.md"), "expected task-flow referenced from Go comments")
		require.True(t, fixture.HasCodeRef(refs, "notes/sync-strategy.md"), "expected sync-strategy referenced from Go comments")
		require.True(t, fixture.HasCodeRef(refs, "notes/product-brief.md"), "expected product-brief referenced from Go block comment")
		require.True(t, fixture.HasCodeRef(refs, "notes/release-plan.md"), "expected release-plan referenced via @mention")
	})

	t.Run("function_anchor_matches_worker_call", func(t *testing.T) {
		fc := ws.FileContext(t, workerPath, codeRefsByFile)
		require.True(t, fixture.AnchorMatchReason(fc.AnchorMatches, "go-push-updates-callers", "call site matched scope"))
	})

	t.Run("symbol_anchor_matches_definition", func(t *testing.T) {
		fc := ws.FileContext(t, todoPath, codeRefsByFile)
		require.True(t, fixture.AnchorMatchReason(fc.AnchorMatches, "go-push-updates", "symbol matched scope"))
	})
}
