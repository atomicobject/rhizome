package cmd

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/stretchr/testify/require"
)

func TestBestSnippet_PrefersIntelOverDocLinks(t *testing.T) {
	t.Parallel()

	snippet := bestSnippet([]search.Evidence{
		{Type: "doc_link", RawScore: 1.0, Details: map[string]string{"snippet": "from doc_link"}},
		{Type: "intel_fts_match", RawScore: 0.2, Details: map[string]string{"snippet": "from intel"}},
	})
	require.Equal(t, "from intel", snippet)
}
