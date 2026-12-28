package views

import (
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

func TestFieldCandidatesBeyondPathLimit(t *testing.T) {
	files := map[string]string{"tasks/t.md": "# Task\n"}
	for i := range 200 {
		files[fmt.Sprintf("people/%03d.md", i)] = fmt.Sprintf("---\nname: Decoy %03d\n---\n# Later %03d\n", i, i)
	}
	files["people/z.md"] = "---\ntitle: Aardvark\nname: Zoë Target\n---\n# Person\n"
	files["people/zz.md"] = "---\ntitle: Aardvark\nname: Ada Target\n---\n# Person\n"
	_, spy, indexed, general := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, nil)
	view := viewconfig.GeneratedTypeID("Task")
	search := func(t *testing.T, svc *Service, q string, limit, count int, more bool) []EditCandidate {
		t.Helper()
		got, err := svc.FieldCandidates(t.Context(), view, FieldCandidatesRequest{Field: "owner", Query: q, Limit: limit})
		require.NoError(t, err)
		require.Len(t, got.Candidates, count, q)
		require.Equal(t, more, got.HasMore, q)
		return got.Candidates
	}

	for name, svc := range map[string]*Service{"indexed": indexed, "general": general} {
		t.Run(name, func(t *testing.T) {
			for _, q := range []string{"people/z.md", "  ZOË TARGET  ", "[[people/z|Zoë Target]]"} {
				match := search(t, svc, q, 200, 1, false)[0]
				require.Equal(t, "people/z.md", match.Path)
				require.Equal(t, "Zoë Target", match.Label)
				require.Equal(t, "[[people/z|Zoë Target]]", match.Value)
			}
			first := search(t, svc, "", 200, 200, true)
			require.Equal(t, "people/z.md", first[0].Path)
			require.Equal(t, "people/zz.md", first[1].Path)
			require.Equal(t, first[:1], search(t, svc, "target", 1, 1, true))
			require.Equal(t, first[:2], search(t, svc, "target", 2, 2, false))
			search(t, svc, "decoy", 200, 200, false)
			if svc == indexed {
				require.Zero(t, spy.propertyPathsTotal)
			}

			table, err := svc.Execute(t.Context(), view, ExecuteRequest{Variant: "table"})
			require.NoError(t, err)
			owner := capabilityByKey(table.Capabilities, "owner")
			require.NotNil(t, owner.Edit)
			require.Equal(t, first, owner.Edit.Candidates)
		})
	}

	opts := indexed.opts
	opts.SourceResolver = nil
	opts.ReadOverlay = &ontologyquery.ReadOverlay{
		SourceFormat:         "markdown",
		UpdatedContentByPath: map[string]string{"people/z.md": "---\ntitle: Zulu\nname: Staged person\n---\n# Person\n"},
		TouchedPaths:         []string{"people/z.md"},
	}
	index, err := noderead.BuildReadOverlayIndex(t.Context(), opts.Schema, opts.ReadOverlay)
	require.NoError(t, err)
	opts.ReadOverlay.Index = index
	staged := New(opts)
	match := search(t, staged, "staged person", 50, 1, false)[0]
	require.Equal(t, "[[people/z|Staged person]]", match.Value)
	search(t, staged, "Zoë Target", 50, 0, false)
}
