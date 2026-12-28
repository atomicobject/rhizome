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
