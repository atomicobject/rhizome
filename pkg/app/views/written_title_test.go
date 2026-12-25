package views

import (
	"context"
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

// A view names the written header with frontmatter.title and the shown title
// with title.
func TestViewSeparatesWrittenTitleFromShownTitle(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, field, line, other string
		keys                     []string
	}{
		{"frontmatter", `title: String`, "title: %s\n---\n", "", []string{"frontmatter.title", "frontmatter.Title"}},
		{"renamed beside a title header", `title: String @field(source: "displayTitle")`, "title: Base\ndisplayTitle: %s\n---\n", "title: Base\n", []string{"frontmatter.displayTitle", "frontmatter.title"}},
		{"renamed", `title: String @field(source: "displayTitle")`, "displayTitle: %s\n---\n", "", []string{"frontmatter.displayTitle", "frontmatter.displaytitle", "frontmatter.title"}},
		{"inline", `title: String @field(sourceKind: INLINE)`, "---\ntitle:: %s\n", "", []string{"inline.title"}},
		{"nested", `title: String @field(path: "meta.title")`, "meta:\n  title: %s\n---\n", "", []string{"frontmatter.title"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeSourceFixture(t, root, ".rhizome/ontology/schema.graphql", `type Report @node(paths: ["reports/*.md"]) { `+test.field+` headline: String @display(role: TITLE) }`)
			writeSourceFixture(t, root, "reports/a.md", "---\nheadline: Shown B\n"+fmt.Sprintf(test.line, "Written A"))
			writeSourceFixture(t, root, "reports/b.md", "---\nheadline: Shown A\n"+fmt.Sprintf(test.line, "Written B"))
			writeSourceFixture(t, root, "reports/c.md", "---\nheadline: Shown C\nunrelated: Base\n"+test.other+"---\n")
			service, _ := indexTypeViewsFixture(t, root)
			titles := func(request ExecuteRequest) []string {
				response, err := service.Execute(context.Background(), viewconfig.GeneratedTypeID("Report"), request)
				require.NoError(t, err)
				return rowTitles(response.Rows)
			}
			filter := func(field, value string) []string {
				return titles(ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: field, Op: "eq", Value: value}}})
			}
			for _, key := range test.keys {
				require.Equal(t, []string{"Shown A"}, filter(key, "written b"), key)
				require.Empty(t, filter(key, "Shown A"), key)
				require.Empty(t, filter(key, "Base"), key)
				require.Equal(t, []string{"Shown B", "Shown A", "Shown C"}, titles(ExecuteRequest{Sort: []viewconfig.SortSpec{{Field: key}}}), key)
			}
			require.Equal(t, []string{"Shown A"}, filter("title", "Shown A"))
			require.Equal(t, []string{"Shown A", "Shown B", "Shown C"}, titles(ExecuteRequest{Sort: []viewconfig.SortSpec{{Field: "title"}}}))
		})
	}
}
