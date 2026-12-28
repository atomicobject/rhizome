package views

import (
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

func TestFieldCandidatesBeyondPathLimit(t *testing.T) {
	files := map[string]string{"tasks/t.md": "# Task\n"}
	for i := range 200 {
		files[fmt.Sprintf("people/%03d.md", i)] = fmt.Sprintf("---\nname: Decoy %03d\n---\n# Later %03d\n", i, i)
	}
	files["people/z.md"] = "---\nname: Zoë Target\n---\n# Aardvark\n"
	_, _, indexed, general := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, nil)
	for name, svc := range map[string]*Service{"indexed": indexed, "general": general} {
		t.Run(name, func(t *testing.T) {
			for _, q := range []string{"people/z.md", "  ZOË TARGET  ", "[[people/z|Zoë Target]]", ""} {
				got, err := svc.FieldCandidates(t.Context(), viewconfig.GeneratedTypeID("Task"), FieldCandidatesRequest{Field: "owner", Query: q, Limit: 200})
				require.NoError(t, err)
				t.Logf("q=%q count=%d hasMore=%v", q, len(got.Candidates), got.HasMore)
				if q == "" {
					require.Len(t, got.Candidates, 200)
					require.True(t, got.HasMore)
				} else if len(got.Candidates) != 1 || got.HasMore {
					t.Errorf("q=%q want one complete match", q)
					continue
				}
				require.Equal(t, "people/z.md", got.Candidates[0].Path)
				require.Equal(t, "Zoë Target", got.Candidates[0].Label)
				require.Equal(t, "[[people/z|Zoë Target]]", got.Candidates[0].Value)
			}
		})
	}
}
