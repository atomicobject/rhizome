package views

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedRowsIdentifyTheirRenderedSource(t *testing.T) {
	const path = "notes/one.md"
	const disk = "# First note\n\n- Keep it #choice\n  status:: live\n- Drop it #choice\n"
	const preview = "# First note\n\n- Keep it #choice\n  status:: proposed\n- Drop it #choice\n"
	service, _ := newTypeViewsService(t, map[string]string{path: disk})
	check := func(s *Service, content string) {
		result, err := s.Execute(t.Context(), viewconfig.GeneratedTypeID("Choice"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		require.Len(t, result.Rows, 2)
		for _, row := range result.Rows {
			require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(content))), row.RowRevision)
		}
	}
	check(service, disk)
	opts := service.opts
	opts.ReadOverlay = &noderead.ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{path: preview}, TouchedPaths: []string{path}}
	opts.SourceResolver = nil
	check(New(opts), preview)
}
