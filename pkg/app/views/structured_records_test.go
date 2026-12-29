package views

import (
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/internal/testkit/recordfixture"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func structuredServiceView(t *testing.T, services string) *Service {
	t.Helper()
	files := recordfixture.Files()
	files["model/services.yaml"] = services
	files[".rhizome/ontology/schema.graphql"] = recordfixture.SDL
	files[".rhizome/source-ownership.yml"] = "sources:\n  - owner: Fixture author\n    reason: Change this with the owning tool.\n    paths: [model/**]\n"
	root := testkit.Vault(t, files)
	vault := obsidian.VaultDefinition{Root: root, Includes: recordfixture.Includes}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome/db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	metadata := testkit.NoteMetadataIndexer(t)
	runtime, err := ontologytest.Publish(t.Context(), metadata, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	formats, err := metadata.FormatRuntime()
	require.NoError(t, err)
	return New(ServiceOptions{VaultPath: root, VaultDef: vault, NoteReader: &obsidian.Note{}, Store: store, Schema: runtime.Schema, QueryDeps: ontologyquery.Deps{VaultDef: vault, Store: store, NoteReader: &obsidian.Note{}, NoteFormats: formats}, Views: []viewconfig.ViewDefinition{{
		APIVersion: viewconfig.APIVersion, ID: "services", Name: "Services", SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Service"}, Mount: viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone}, Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "id"}, {Field: "empty"}, {Field: "refs"}}}},
	}}})
}

func TestRecordStringGroupsKeepTrimmedKeys(t *testing.T) {
	t.Parallel()
	service := structuredServiceView(t, `services: [{id: A, name: " Billing "}, {id: B, name: Billing}]`)
	for _, field := range []string{"name", "inline.name"} {
		result, err := service.Execute(t.Context(), "services", ExecuteRequest{
			Group:   &viewconfig.GroupSpec{Field: field},
			Filters: []viewconfig.FilterSpec{{Field: field, Op: "eq", Value: "Billing"}},
		})
		require.NoError(t, err, field)
		require.Len(t, result.Rows, 2, field)
		require.Len(t, result.Groups, 1, field)
		require.Equal(t, "Billing", result.Groups[0].Value, field)
	}
}

func TestStandardViewsReadStructuredValuesAndPresence(t *testing.T) {
	t.Parallel()
	service := structuredServiceView(t, recordfixture.Services)
	for _, request := range []ExecuteRequest{
		{},
		{Filters: []viewconfig.FilterSpec{{Field: "refs", Op: "exists"}}},
	} {
		result, err := service.Execute(t.Context(), "services", request)
		require.NoError(t, err)
		require.Len(t, result.Rows, 2)
		require.NotEqual(t, result.Rows[0].Ref.NodeID, result.Rows[1].Ref.NodeID)
		for _, row := range result.Rows {
			require.Equal(t, "Shared title", row.Title)
			require.Contains(t, row.Path, "#record:")
			require.Equal(t, "Service", row.ResolvedType)
			require.Contains(t, row.ReadOnlyReason, "owning tool")
		}
	}
}

func TestRecordViewSortPreservesEmptyStringAndExcludesNullAndContainers(t *testing.T) {
	t.Parallel()
	service := structuredServiceView(t, `services:
  - id: A
    name: Pay
  - id: B
    name: ""
  - id: C
    name: ~
  - id: D
  - id: E
    name: {x: 1}
  - id: F
    name: []
  - id: G
    name: "🎉 done"
`)
	rowIDs := func(rows []TableRow) []string {
		out := make([]string, 0, len(rows))
		for _, row := range rows {
			out = append(out, row.Fields["id"].(string))
		}
		return out
	}

	pushedAsc, err := service.Execute(t.Context(), "services", ExecuteRequest{
		Sort: []viewconfig.SortSpec{{Field: "name", Direction: "asc"}},
	})
	require.NoError(t, err)
	pushedAscIDs := rowIDs(pushedAsc.Rows)
	require.Equal(t, []string{"B", "A", "G"}, pushedAscIDs[:3])
	require.ElementsMatch(t, []string{"C", "D", "E", "F"}, pushedAscIDs[3:])

	pushedDesc, err := service.Execute(t.Context(), "services", ExecuteRequest{
		Sort: []viewconfig.SortSpec{{Field: "name", Direction: "desc"}},
	})
	require.NoError(t, err)
	pushedDescIDs := rowIDs(pushedDesc.Rows)
	require.Equal(t, []string{"G", "A", "B"}, pushedDescIDs[:3])
	require.Equal(t, pushedAscIDs[3:], pushedDescIDs[3:])

	// Residual secondary sort (refs is not pushable) and reversed primary/secondary
	// order must preserve explicit "" and keep null/mapping/empty-array/absent last.
	for _, tc := range []struct {
		name string
		sort []viewconfig.SortSpec
		want []string
	}{
		{"name asc then refs asc", []viewconfig.SortSpec{{Field: "name", Direction: "asc"}, {Field: "refs", Direction: "asc"}}, pushedAscIDs},
		{"refs asc then name asc", []viewconfig.SortSpec{{Field: "refs", Direction: "asc"}, {Field: "name", Direction: "asc"}}, pushedAscIDs},
		{"name desc then refs asc", []viewconfig.SortSpec{{Field: "name", Direction: "desc"}, {Field: "refs", Direction: "asc"}}, pushedDescIDs},
		{"refs asc then name desc", []viewconfig.SortSpec{{Field: "refs", Direction: "asc"}, {Field: "name", Direction: "desc"}}, pushedDescIDs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := service.Execute(t.Context(), "services", ExecuteRequest{Sort: tc.sort})
			require.NoError(t, err)
			require.Equal(t, tc.want, rowIDs(res.Rows))
		})
	}
}
