package web

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	"github.com/atomicobject/rhizome/pkg/app/unifiedsearch/application"
	"github.com/stretchr/testify/require"
)

func TestLexicalSearchExcludesAnchorMetadataFromPages(t *testing.T) {
	srv := newFixtureServer(t, prepareWebFixtureVault(t), nil)
	for _, profile := range []application.Profile{application.ProfileInteractive, application.ProfileAgent} {
		t.Run(string(profile), func(t *testing.T) {
			opts := agentapi.SemanticQueryOptions{
				Profile: profile, Query: "PushUpdates", Scope: "code", PathPrefix: "go/todo", Limit: 1, LexicalOnly: true,
			}
			control, err := agentapi.SemanticQueryUnifiedWithOptions(t.Context(), srv.semanticConfig(), opts)
			require.NoError(t, err)
			require.Len(t, control.Matches, 1)
			require.Equal(t, "go/todo/todo.go", control.Matches[0].Path)

			opts.Query = "anchor"
			page, err := agentapi.SemanticQueryUnifiedWithOptions(t.Context(), srv.semanticConfig(), opts)
			require.NoError(t, err)
			require.Zero(t, page.Total)
			require.Empty(t, page.Matches)
			require.Empty(t, page.ContinuationToken)
		})
	}
}
