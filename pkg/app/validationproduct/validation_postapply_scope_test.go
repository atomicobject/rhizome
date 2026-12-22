package validationproduct

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

const editScopeSchema = `
type Team @node(paths: ["teams/*.md"]) {
  name: String!
  members: [Person!] @link(inverse: "team")
}
type Person @node(paths: ["people/*.md"]) {
  name: String!
  role: String
  team: Team @link(inverse: "members")
}
type Guest @node(paths: ["people/*.md"]) {
  name: String!
}
`

const editScopeNote = "---\ntype: Person\nname: Ada\nrole: maker\nteam: \"[[core]]\"\n---\n# Ada\nWorks with [[ben]].\n\n## Notes\n- [ ] first\n"

// An edit may skip the notes around it only when they would come out the same.
// Each case compares the edited index with one built from scratch.
func TestEditRefreshReassessesNeighborsOnlyWhenTheyCanChange(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		from, to string
		alone    bool
		// unindexed is a write to another note that the watcher has not seen.
		unindexed bool
		// interrupted has an earlier edit's metadata published without its ontology.
		interrupted bool
	}{
		"checkbox":                  {from: "- [ ] first", to: "- [x] first", alone: true},
		"field":                     {from: "role: maker", to: "role: lead", alone: true},
		"title":                     {from: "# Ada", to: "# Ada L"},
		"link label":                {from: "[[ben]]", to: "[[ben|Benjamin]]", alone: true},
		"heading":                   {from: "## Notes", to: "## Log"},
		"alias":                     {from: "role: maker", to: "aliases: [ada-l]"},
		"body link":                 {from: "[[ben]]", to: "[[cat]]"},
		"relation target":           {from: "team: \"[[core]]\"", to: "team: \"[[web]]\""},
		"relation gone":             {from: "team: \"[[core]]\"\n", to: ""},
		"type":                      {from: "type: Person", to: "type: Guest"},
		"now invalid":               {from: "name: Ada\n", to: "", alone: true},
		"next to a stale note":      {from: "- [ ] first", to: "- [x] first", alone: true, unindexed: true},
		"after an interrupted edit": {from: "- [ ] first", to: "- [x] first", interrupted: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			root := t.TempDir()
			write := func(rel, content string) {
				require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644))
			}
			write(".rhizome/ontology/schema.graphql", editScopeSchema)
			write("people/ada.md", editScopeNote)
			write("people/ben.md", "---\ntype: Person\nname: Ben\n---\n# Ben\nSee [[ada#Notes]] and [[ada-l]].\n")
			write("people/cat.md", "---\ntype: Person\nname: Cat\n---\n# Cat\n")
			write("teams/core.md", "---\ntype: Team\nname: Core\nmembers:\n  - \"[[ada]]\"\n  - \"[[ben]]\"\n---\n# Core\n")
			write("teams/web.md", "---\ntype: Team\nname: Web\n---\n# Web\n")
			request := ValidationProjectionRequest{VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root}, NoteMetadata: testkit.NoteMetadataIndexer(t), Target: ValidationProjectionLive}
			initial, err := RefreshValidationProjection(ctx, request)
			require.NoError(t, err)
			require.NoError(t, initial.Close())

			require.Equal(t, 1, strings.Count(editScopeNote, tc.from))
			note := editScopeNote
			if tc.interrupted {
				note = strings.Replace(note, "[[ben]]", "[[cat]]", 1)
				write("people/ada.md", note)
				publishMetadataForTest(t, ctx, request, "people/ada.md")
			}
			if tc.unindexed {
				write("teams/core.md", "---\ntype: Team\nname: Core\nmembers:\n  - \"[[ben]]\"\n---\n# Core\n")
			}
			write("people/ada.md", strings.Replace(note, tc.from, tc.to, 1))
			lease, held, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{})
			require.NoError(t, err)
			require.True(t, held)
			projection := refreshExactPathForTest(t, ctx, lease, request, "people/ada.md")
			require.NoError(t, lease.Release())
			if tc.alone {
				require.Equal(t, 1, projection.Counters.OntologyNotesConsidered)
			} else {
				require.Greater(t, projection.Counters.OntologyNotesConsidered, 1)
			}
			require.NoError(t, projection.Close())
			if tc.unindexed {
				watched, err := RefreshValidationProjection(ctx, request)
				require.NoError(t, err)
				require.NoError(t, watched.Close())
			}
			edited := derivedRowsForTest(t, root)

			require.NoError(t, os.RemoveAll(filepath.Dir(repoconfig.UnifiedIndexPath(root, ""))))
			write(".rhizome/ontology/schema.graphql", editScopeSchema)
			rebuilt, err := RefreshValidationProjection(ctx, request)
			require.NoError(t, err)
			require.NoError(t, rebuilt.Close())
			require.Equal(t, derivedRowsForTest(t, root), edited)
		})
	}
}

func refreshExactPathForTest(t *testing.T, ctx context.Context, lease *indexlock.Lease, request ValidationProjectionRequest, path string) *ValidationProjectionResult {
	t.Helper()
	request = normalizeValidationProjectionRequest(request)
	request.ExactPaths = &ValidationProjectionPaths{Changed: stringPathsToNotePaths([]string{path})}
	projection, err := refreshValidationProjectionWithHeldIndexLock(ctx, lease, request)
	require.NoError(t, err)
	return projection
}

func publishMetadataForTest(t *testing.T, ctx context.Context, request ValidationProjectionRequest, path string) {
	t.Helper()
	store, err := sqlitefixture.Open(repoconfig.UnifiedIndexPath(request.VaultPath, ""))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	delta, err := request.NoteMetadata.BuildPathDelta(ctx, request.VaultDef, &obsidian.Note{}, store, []string{path}, nil)
	require.NoError(t, err)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *delta))
}

func derivedRowsForTest(t *testing.T, root string) map[string][]string {
	t.Helper()
	store, err := sqlitefixture.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	rows := snapshotValidationProjectionRows(t, &ValidationProjectionResult{Runtime: &ontology.Runtime{Store: store}})
	for name, query := range map[string]string{
		"assessments": `SELECT note_path, declared_type, resolved_type, has_issues, type_ambiguous, assessment_json FROM ontology_note_assessments`,
		"states":      `SELECT note_path, input_fingerprint, resolved_type FROM ontology_note_state`,
		"types":       `SELECT note_path, type_name FROM ontology_note_types`,
		"edges":       `SELECT src_path, src_node_id, relation_name, dst_path, dst_node_id, dst_type, provenance, structural, occurrences_json FROM ontology_edges`,
		"fields":      `SELECT node_id, field_name, list_ordinal, value_text, value_norm, target_node_id, target_note_path, target_type_name, source_presence FROM ontology_node_field_values`,
		"labels":      `SELECT src_path, dst_path, kind, link_text FROM graph_doc_edges`,
		"issues":      `SELECT error_json FROM ontology_schema_state`,
	} {
		result, err := store.DB().Query(query)
		require.NoError(t, err, name)
		columns, err := result.Columns()
		require.NoError(t, err)
		for result.Next() {
			values, dest := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				dest[i] = &values[i]
			}
			require.NoError(t, result.Scan(dest...))
			rows[name] = append(rows[name], fmt.Sprintf("%s", values))
		}
		require.NoError(t, result.Err())
		sort.Strings(rows[name])
	}
	return rows
}
