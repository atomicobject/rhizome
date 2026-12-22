package views

import (
	"context"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestExecuteGroupsLinkFieldsByTargetTitle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service := newLinkGroupService(t, map[string]string{
		"opportunities/IP opportunity - AI.md":   "# AI in products\n",
		"opportunities/IP opportunity - beta.md": "# beta tooling\n",
		"opportunities/zz.md":                    "# Cost savings\n",
		"ideas/one.md":                           "---\nopportunities:\n  - \"[[IP opportunity - AI]]\"\n  - \"[[opportunities/IP opportunity - beta|Beta alias]]\"\ncategory: \"[[IP opportunity - AI]]\"\n---\n# One\n",
		"ideas/two.md":                           "---\nopportunities:\n  - \"[[opportunities/IP opportunity - AI|the AI one]]\"\ncategory: \"[[zz]]\"\n---\n# Two\n",
		"ideas/three.md":                         "---\nopportunities:\n  - \"[[Missing opportunity]]\"\n---\n# Three\n",
		"ideas/four.md":                          "# Four\n",
	}, nil)

	type group struct {
		Label string
		Rows  []string
	}
	groupsFor := func(field string) ([]group, ExecuteResponse) {
		t.Helper()
		resp, err := service.Execute(ctx, "ideas", ExecuteRequest{
			Group: &viewconfig.GroupSpec{Field: field},
			Sort:  []viewconfig.SortSpec{{Field: "title"}},
		})
		require.NoError(t, err)
		out := make([]group, 0, len(resp.Groups))
		for _, g := range resp.Groups {
			out = append(out, group{Label: g.Label, Rows: rowTitles(resp.Rows[g.RowStart:g.RowEnd])})
		}
		return out, resp
	}

	listGroups, resp := groupsFor("opportunities")
	require.Equal(t, []group{
		{Label: "AI in products", Rows: []string{"One", "Two"}},
		{Label: "beta tooling", Rows: []string{"One"}},
		{Label: "Missing opportunity", Rows: []string{"Three"}},
		{Label: "No opportunities", Rows: []string{"Four"}},
	}, listGroups)
	// "One" links to two opportunities, so it fills two rows but is one record.
	require.Equal(t, 5, resp.PageInfo.Total)
	require.Equal(t, 4, resp.PageInfo.Records)
	// A group's value stays a writable link so moves into it can stage it.
	require.Equal(t, "[[opportunities/IP opportunity - AI]]", resp.Groups[0].Value)
	capability, ok := resolveCapability(resp.Capabilities, "opportunities")
	require.True(t, ok)
	require.True(t, capability.Groupable)

	singleGroups, resp := groupsFor("category")
	require.Equal(t, []group{
		{Label: "AI in products", Rows: []string{"One"}},
		{Label: "Cost savings", Rows: []string{"Two"}},
		{Label: "No category", Rows: []string{"Four", "Three"}},
	}, singleGroups)
	// Filter options for a faceted link field name their targets by title.
	capability, ok = resolveCapability(resp.Capabilities, "category")
	require.True(t, ok)
	require.NotNil(t, capability.Facets)
	require.Equal(t, map[string]string{
		"[[opportunities/IP opportunity - AI]]": "AI in products",
		"[[opportunities/zz]]":                  "Cost savings",
	}, capability.Facets.Labels)

	board, err := service.Execute(ctx, "ideas", ExecuteRequest{Variant: "kanban"})
	require.NoError(t, err)
	require.NotNil(t, board.Board)
	columns := make([]string, 0, len(board.Board.Columns))
	for _, column := range board.Board.Columns {
		columns = append(columns, column.Label)
	}
	require.Equal(t, []string{"AI in products", "Cost savings", "No category"}, columns)
}

// Link groups take their value and key from the target, not from whichever
// row sorts first, so collapse state, group.values overrides, and board moves
// stay stable when the sort changes.
func TestLinkGroupsUseTargetIdentityWhateverTheSpelling(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	values := []viewconfig.GroupValueSpec{
		{Value: "[[AI]]", Label: "AI column", Order: 2},
		{Value: "[[opportunities/zz]]", Label: "Savings", Order: 1},
	}
	service := newLinkGroupService(t, map[string]string{
		"opportunities/AI.md": "# AI in products\n",
		"opportunities/zz.md": "# Cost savings\n",
		"ideas/a.md":          "---\ncategory: \"[[AI]]\"\n---\n# A\n",
		"ideas/b.md":          "---\ncategory: \"[[opportunities/AI|the AI one]]\"\n---\n# B\n",
		"ideas/c.md":          "---\ncategory: \"[[zz]]\"\n---\n# C\n",
		"ideas/d.md":          "---\ncategory: \"[[ghost|Ghost note]]\"\n---\n# D\n",
	}, &viewconfig.GroupSpec{Field: "category", Values: values})

	type group struct{ Key, Value, Label string }
	groupsFor := func(direction string) []group {
		t.Helper()
		resp, err := service.Execute(ctx, "ideas", ExecuteRequest{
			Group: &viewconfig.GroupSpec{Field: "category", Values: values},
			Sort:  []viewconfig.SortSpec{{Field: "title", Direction: direction}},
		})
		require.NoError(t, err)
		out := make([]group, 0, len(resp.Groups))
		for _, g := range resp.Groups {
			out = append(out, group{Key: g.Key, Value: g.Value, Label: g.Label})
		}
		return out
	}
	ascending := groupsFor("asc")
	require.Equal(t, []group{
		{Key: "category=" + url.QueryEscape("[[opportunities/zz]]"), Value: "[[opportunities/zz]]", Label: "Savings"},
		{Key: "category=" + url.QueryEscape("[[opportunities/AI]]"), Value: "[[opportunities/AI]]", Label: "AI column"},
		// An unresolved link shows its alias, as table cells and previews do.
		{Key: "category=" + url.QueryEscape("[[ghost|Ghost note]]"), Value: "[[ghost|Ghost note]]", Label: "Ghost note"},
	}, ascending)
	require.Equal(t, ascending, groupsFor("desc"))

	// Two spellings of one target are one filter option.
	resp, err := service.Execute(ctx, "ideas", ExecuteRequest{})
	require.NoError(t, err)
	capability, ok := resolveCapability(resp.Capabilities, "category")
	require.True(t, ok)
	require.NotNil(t, capability.Facets)
	require.Equal(t, []any{"[[ghost|Ghost note]]", "[[opportunities/AI]]", "[[opportunities/zz]]"}, capability.Facets.Values)
	require.Equal(t, map[string]string{
		"[[opportunities/AI]]": "AI in products",
		"[[opportunities/zz]]": "Cost savings",
	}, capability.Facets.Labels)

	// Choosing a canonical option keeps rows written in every spelling.
	filtered, err := service.Execute(ctx, "ideas", ExecuteRequest{
		Filters: []viewconfig.FilterSpec{{Field: "category", Op: "eq", Value: "[[opportunities/AI]]"}},
	})
	require.NoError(t, err)
	titles := make([]string, 0, len(filtered.Rows))
	for _, row := range filtered.Rows {
		titles = append(titles, row.Title)
	}
	require.ElementsMatch(t, []string{"A", "B"}, titles)

	// Configured board columns match the target however the config spells it.
	board, err := service.Execute(ctx, "ideas", ExecuteRequest{Variant: "kanban", Sort: []viewconfig.SortSpec{{Field: "title", Direction: "desc"}}})
	require.NoError(t, err)
	require.NotNil(t, board.Board)
	columns := make([]group, 0, len(board.Board.Columns))
	for _, column := range board.Board.Columns {
		columns = append(columns, group{Key: column.Key, Value: column.Value, Label: column.Label})
	}
	require.Equal(t, ascending, columns)
}

// Hydration failures before and after paging report one warning, not two.
func TestRelationHydrationFailureWarnsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	require.NoError(t, store.Close())
	vaultDef := obsidian.VaultDefinition{Name: "closed", Path: root}
	scope := noderead.NewService(vaultDef, &obsidian.Note{}, store, &ontoschema.Schema{}).NewScope(noderead.ScopeOptions{})
	row := testRow("ideas/a.md", "A", map[string]any{"owner": "[[x]]"})
	row.RelationValues = map[string][]TableRelationValue{"owner": {{Value: "[[x]]", Ref: &ontology.NodeRef{NotePath: "x.md", Kind: ontology.NodeKindNote}}}}
	service := New(ServiceOptions{
		Views: []viewconfig.ViewDefinition{testViewDefinition("work")},
		SourceResolver: SourceResolverFunc(func(context.Context, viewconfig.ViewDefinition, ExecuteRequest) (SourceResult, error) {
			return SourceResult{
				Rows:          []TableRow{row},
				Capabilities:  []FieldCapability{{Key: "owner", CanonicalField: "owner", ValueKind: "relation"}},
				relationScope: scope,
			}, nil
		}),
	})
	resp, err := service.Execute(ctx, "work", ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "owner"}})
	require.NoError(t, err)
	failures := 0
	for _, warning := range resp.Warnings {
		if warning.Code == "view_relation_hydration_failed" {
			failures++
		}
	}
	require.Equal(t, 1, failures)
}

// Group headers need titles only for rows that pass the filters; facet
// options need them for every source row.
func TestGroupOnlyLinkTitlesHydrateFilteredRows(t *testing.T) {
	t.Parallel()
	link := func(path string) []TableRelationValue {
		return []TableRelationValue{{Value: "[[" + path + "]]", Ref: &ontology.NodeRef{NotePath: path + ".md", Kind: ontology.NodeKindNote}}}
	}
	hidden := TableRow{RelationValues: map[string][]TableRelationValue{"owner": link("hidden"), "team": link("hidden-team")}}
	shown := TableRow{RelationValues: map[string][]TableRelationValue{"owner": link("shown"), "team": link("shown-team")}}
	capabilities := []FieldCapability{
		{Key: "owner", CanonicalField: "owner", ValueKind: "relation"},
		{Key: "team", CanonicalField: "team", ValueKind: "relation", Facets: &FacetCapability{}},
	}
	refs := groupAndFacetRelationRefs([]TableRow{hidden, shown}, []TableRow{shown}, capabilities, &viewconfig.GroupSpec{Field: "owner"})
	paths := make([]string, 0, len(refs))
	for _, ref := range refs {
		paths = append(paths, ref.NotePath)
	}
	require.ElementsMatch(t, []string{"hidden-team.md", "shown-team.md", "shown.md"}, paths)
}

func newLinkGroupService(t *testing.T, files map[string]string, group *viewconfig.GroupSpec) *Service {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	writeSourceFixture(t, root, ".rhizome/ontology/schema.graphql", `
type Opportunity @node(paths: ["opportunities/**/*.md"]) {
  name: String @field(source: "name")
  rank: Float @field(sources: ["rank", "oldRank"]) @display(role: RANK)
}

type Idea @node(paths: ["ideas/**/*.md"]) {
  opportunities: [Opportunity!] @link(source: "opportunities")
  category: Opportunity @link(source: "category")
}
`)
	for path, body := range files {
		writeSourceFixture(t, root, path, body)
	}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	vaultDef := obsidian.VaultDefinition{Name: "group-links", Path: root, Links: obsidian.LinkTypeBoth}
	runtime, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	execSchema, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)
	return New(ServiceOptions{
		VaultPath:  root,
		VaultDef:   vaultDef,
		NoteReader: &obsidian.Note{},
		Store:      store,
		Schema:     runtime.Schema,
		ExecSchema: execSchema,
		QueryDeps:  ontologyquery.Deps{VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: store},
		Views: []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion,
			ID:         "ideas",
			Name:       "Ideas",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Idea"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{Group: group},
			Variants: viewconfig.VariantSet{
				Table:  &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}}},
				Kanban: &viewconfig.KanbanVariant{ColumnField: "category"},
			},
		}},
	})
}

// Link groups, board columns, and relation lanes list targets by their type's
// RANK field; unranked and unresolved targets follow by title.
func TestLinkGroupsFollowTargetRank(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service := newLinkGroupService(t, map[string]string{
		"opportunities/a.md": "---\nrank: 3\n---\n# Alpha\n",
		"opportunities/b.md": "---\noldRank: 1\n---\n# Beta\n",
		"opportunities/c.md": "---\nrank: 2.5\n---\n# Gamma\n",
		"opportunities/d.md": "# Delta\n",
		"ideas/one.md":       "---\nopportunities: [\"[[a]]\", \"[[d]]\"]\ncategory: \"[[a]]\"\n---\n# One\n",
		"ideas/two.md":       "---\nopportunities: [\"[[b]]\", \"[[c]]\"]\ncategory: \"[[d]]\"\n---\n# Two\n",
		"ideas/three.md":     "---\nopportunities: [\"[[Missing]]\", \"[[b]]\"]\ncategory: \"[[c]]\"\n---\n# Three\n",
	}, nil)

	resp, err := service.Execute(ctx, "ideas", ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "opportunities"}})
	require.NoError(t, err)
	labels := make([]string, 0, len(resp.Groups))
	for _, g := range resp.Groups {
		labels = append(labels, g.Label)
	}
	require.Equal(t, []string{"Beta", "Gamma", "Alpha", "Delta", "Missing"}, labels)

	board, err := service.Execute(ctx, "ideas", ExecuteRequest{Variant: "kanban", LaneField: "opportunities"})
	require.NoError(t, err)
	require.NotNil(t, board.Board)
	columns := make([]string, 0, len(board.Board.Columns))
	for _, column := range board.Board.Columns {
		columns = append(columns, column.Label)
	}
	require.Equal(t, []string{"Gamma", "Alpha", "Delta"}, columns)
	lanes := make([]string, 0, len(board.Board.Lanes))
	for _, lane := range board.Board.Lanes {
		lanes = append(lanes, lane.Label)
	}
	require.Equal(t, []string{"Beta", "Gamma", "Alpha", "Delta", "Missing"}, lanes, "Beta has two ideas but ranks first anyway")
}

// Residual filtering matches a canonical option to the row's resolved target,
// however the note spelled the link.
func TestResidualLinkFilterMatchesCanonicalOption(t *testing.T) {
	t.Parallel()
	row := TableRow{
		Fields: map[string]any{"category": "[[AI]]"},
		RelationValues: map[string][]TableRelationValue{
			"category": {{Value: "[[AI]]", Ref: &ontology.NodeRef{NotePath: "opportunities/AI.md"}}},
		},
	}
	caps := map[string]FieldCapability{"category": {Key: "category", CanonicalField: "category", ValueKind: "relation"}}
	for _, filter := range []viewconfig.FilterSpec{
		{Field: "category", Op: "eq", Value: "[[opportunities/AI]]"},
		{Field: "category", Op: "in", Values: []string{"[[opportunities/zz]]", "[[opportunities/AI]]"}},
	} {
		ok, err := rowMatchesFilter(row, filter, caps)
		require.NoError(t, err)
		require.True(t, ok, filter.Op)
	}
	ok, err := rowMatchesFilter(row, viewconfig.FilterSpec{Field: "category", Op: "neq", Value: "[[opportunities/AI]]"}, caps)
	require.NoError(t, err)
	require.False(t, ok)
}

// A relation lane ranks every target, not only the first eight a row links.
func TestRelationLanesRankEveryLink(t *testing.T) {
	t.Parallel()
	files := map[string]string{"opportunities/z.md": "---\nrank: 0\n---\n# Zed\n"}
	links := ""
	for i := 1; i <= 8; i++ {
		files[fmt.Sprintf("opportunities/o%d.md", i)] = fmt.Sprintf("---\nrank: %d\n---\n# O%d\n", i, i)
		links += fmt.Sprintf("\"[[o%d]]\", ", i)
	}
	files["ideas/one.md"] = "---\nopportunities: [" + links + "\"[[z]]\"]\n---\n# One\n"
	board, err := newLinkGroupService(t, files, nil).Execute(context.Background(), "ideas", ExecuteRequest{Variant: "kanban", LaneField: "opportunities"})
	require.NoError(t, err)
	require.NotNil(t, board.Board)
	require.NotEmpty(t, board.Board.Lanes)
	require.Equal(t, "Zed", board.Board.Lanes[0].Label)
}

// An inline RANK field reads its first value.
func TestRecordRankReadsInlineValue(t *testing.T) {
	t.Parallel()
	field := &ontoschema.Field{Name: "rank", Source: "rank", SourceKind: ontoschema.FieldSourceInline, Display: ontoschema.FieldDisplay{Role: ontoschema.FieldDisplayRoleRank}}
	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{"Opportunity": {Fields: []*ontoschema.Field{field}}}}
	rank, ok := recordRank(schema, noderead.NodeRecord{TypeName: "Opportunity", InlineProps: map[string][]string{"rank": {"2"}}})
	require.True(t, ok)
	require.Equal(t, 2.0, rank)
}

func TestRecordRankUsesFirstAuthoredSource(t *testing.T) {
	t.Parallel()
	rankRole := ontoschema.FieldDisplay{Role: ontoschema.FieldDisplayRoleRank}
	frontmatter := &ontoschema.Field{Name: "rank", Source: "rank", SourceAliases: []string{"oldRank"}, Display: rankRole}
	inline := &ontoschema.Field{Name: "rank", Source: "rank", SourceKind: ontoschema.FieldSourceInline, Display: rankRole}
	cases := map[string]struct {
		field  *ontoschema.Field
		record noderead.NodeRecord
	}{
		"invalid primary hides alias": {frontmatter, noderead.NodeRecord{Frontmatter: map[string]any{"rank": "unknown", "oldrank": 1}}},
		"inline ignores frontmatter":  {inline, noderead.NodeRecord{Frontmatter: map[string]any{"rank": 1}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{"Opportunity": {Fields: []*ontoschema.Field{tc.field}}}}
			tc.record.TypeName = "Opportunity"
			_, ok := recordRank(schema, tc.record)
			require.False(t, ok)
		})
	}
}
