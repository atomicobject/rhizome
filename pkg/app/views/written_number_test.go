package views

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

func TestViewKeepsWrittenNumbersInTextColumnsOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSourceFixture(t, root, ".rhizome/ontology/schema.graphql", `type Release @node(paths: ["releases/*.md"]) { version: String serial: ID tested: [String!] weight: Float label: String @field(source: "weight") target: Place @link code: String @field(source: "target") } type Place @node(paths: ["places/*.md"]) { name: String }`)
	writeSourceFixture(t, root, "releases/a.md", "---\nversion: 1.10\nserial: 2.0\ntested: [2.0, \"3\"]\nweight: 1.10\ntarget: 1.10\n---\n# A\n")
	writeSourceFixture(t, root, "releases/b.md", "---\nversion: 1.1\nweight: 1.1\n---\n# B\n")
	writeSourceFixture(t, root, "places/1.1.md", "# One\n")
	writeSourceFixture(t, root, "places/1.10.md", "# Ten\n")
	service, _ := indexTypeViewsFixture(t, root)
	execute := func(request ExecuteRequest) ExecuteResponse {
		response, err := service.Execute(context.Background(), viewconfig.GeneratedTypeID("Release"), request)
		require.NoError(t, err)
		return response
	}

	rows := execute(ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "version", Op: "eq", Value: "1.10"}}}).Rows
	require.Equal(t, []string{"A"}, rowTitles(rows))
	require.Equal(t, "1.10", rows[0].Fields["version"])
	require.Equal(t, "2.0", rows[0].Fields["serial"])
	require.Equal(t, []string{"2.0", "3"}, rows[0].Fields["tested"])
	require.Equal(t, 1.1, rows[0].Fields["weight"])
	require.Equal(t, "1.10", rows[0].Fields["label"])
	require.Equal(t, "1.10", rows[0].Fields["code"])
	require.Equal(t, "places/1.1.md", rows[0].RelationValues["target"][0].Ref.NotePath)
	require.Len(t, execute(ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "version"}}).Groups, 2)
	require.Len(t, execute(ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "weight"}}).Groups, 1)

	// A frontmatter selector reads the first field declared over that property.
	require.Len(t, execute(ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "frontmatter.version"}}).Groups, 2)
	require.Len(t, execute(ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "frontmatter.weight"}}).Groups, 1)
	rows = execute(ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "frontmatter.version", Op: "eq", Value: "1.10"}}}).Rows
	require.Equal(t, []string{"A"}, rowTitles(rows))
	frontmatter := rows[0].Fields["frontmatter"].(map[string]any)
	require.Equal(t, "1.10", frontmatter["version"])
	require.Equal(t, []string{"2.0", "3"}, frontmatter["tested"])
	require.Equal(t, 1.1, frontmatter["weight"])
	require.Equal(t, 1.1, frontmatter["target"])
}

func TestViewFrontmatterSelectorsFindTheWrittenProperty(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSourceFixture(t, root, ".rhizome/ontology/schema.graphql", `type Release @node(paths: ["releases/*.md"]) { version: String @field(source: "Version") build: String @field(path: "build") name: String @field(sources: ["releaseName", "legacy"]) }`)
	writeSourceFixture(t, root, "releases/a.md", "---\nversion: 1.10\nbuild: 1.10\nreleaseName: 1.10\nlegacy: 9.90\n---\n# A\n")
	writeSourceFixture(t, root, "releases/b.md", "---\nversion: 1.1\nbuild: 1.1\n---\n# B\n")
	service, _ := indexTypeViewsFixture(t, root)
	for _, field := range []string{"frontmatter.version", "frontmatter.build"} {
		response, err := service.Execute(context.Background(), viewconfig.GeneratedTypeID("Release"), ExecuteRequest{Group: &viewconfig.GroupSpec{Field: field}})
		require.NoError(t, err)
		require.Len(t, response.Groups, 2, field)
	}
	response, err := service.Execute(context.Background(), viewconfig.GeneratedTypeID("Release"), ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "version", Op: "eq", Value: "1.10"}}})
	require.NoError(t, err)
	require.Equal(t, []string{"A"}, rowTitles(response.Rows))
	require.Equal(t, 9.9, response.Rows[0].Fields["frontmatter"].(map[string]any)["legacy"])
}
