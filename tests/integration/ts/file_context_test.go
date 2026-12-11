//go:build integration
// +build integration

package integration

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

func TestTS_FileContext(t *testing.T) {
	ctx := context.Background()
	ws := fixture.NewWorkspace(t)
	ws.IndexCodeAnchors(t, ctx)

	compPath := ws.CodePath("tsapp/src/components/SomeComponent.tsx")
	appPath := ws.CodePath("tsapp/src/app/App.tsx")
	codeRefsByFile := ws.BuildCodeRefs(t, nil)

	t.Run("symbol_anchor_matches_component_definition", func(t *testing.T) {
		fc := ws.FileContext(t, compPath, codeRefsByFile)
		require.True(t, fixture.AnchorMatchReason(fc.AnchorMatches, "ts-some-component", "symbol matched scope"))
	})

	t.Run("function_anchor_matches_jsx_usage", func(t *testing.T) {
		fc := ws.FileContext(t, appPath, codeRefsByFile)
		require.True(t, fixture.AnchorMatchReason(fc.AnchorMatches, "ts-some-component-callers", "call site matched scope"))
	})
}
