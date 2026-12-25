package views

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

// A view names the written header with frontmatter.title and the shown title
// with title.
func TestViewSeparatesWrittenTitleFromShownTitle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for path, content := range map[string]string{
		".rhizome/ontology/schema.graphql": `type Report @node(paths: ["reports/*.md"]) { title: String headline: String @display(role: TITLE) }`,
		"reports/b.md":                     "---\ntitle: Written B\nheadline: Shown A\n---\n",
		"reports/a.md":                     "---\ntitle: Written A\nheadline: Shown B\n---\n",
	} {
		writeSourceFixture(t, root, path, content)
	}
	service, _ := indexTypeViewsFixture(t, root)
	for _, test := range []struct {
		field, value string
		want         []string
	}{
		{"frontmatter.title", "Written B", []string{"Shown A"}},
		{"frontmatter.title", "Shown A", []string{}},
		{"title", "Shown A", []string{"Shown A"}},
	} {
		response, err := service.Execute(context.Background(), viewconfig.GeneratedTypeID("Report"), ExecuteRequest{
			Filters: []viewconfig.FilterSpec{{Field: test.field, Op: "eq", Value: test.value}},
		})
		require.NoError(t, err)
		require.Equal(t, test.want, rowTitles(response.Rows), "%s = %s", test.field, test.value)
	}
	for field, want := range map[string][]string{
		"frontmatter.title": {"Shown B", "Shown A"},
		"title":             {"Shown A", "Shown B"},
	} {
		response, err := service.Execute(context.Background(), viewconfig.GeneratedTypeID("Report"), ExecuteRequest{
			Sort: []viewconfig.SortSpec{{Field: field}},
		})
		require.NoError(t, err)
		require.Equal(t, want, rowTitles(response.Rows), "sorted by %s", field)
	}
}
