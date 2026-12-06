package ontology

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// An edit reprojects the changed note, plus the RECORD hosts only when it
// touches a host, a binding key, or a note a host resolved to. Evidence has
// no path restriction, so before this rule every edit reprojected the vault.
func TestRecordBindingInvalidationReprojectsOnlyWhatChanged(t *testing.T) {
	for _, noteEdit := range []bool{false, true} {
		t.Run(map[bool]string{false: "published paths", true: "note edit"}[noteEdit], func(t *testing.T) {
			evidence := func(id, kind, body string) string {
				return "---\nid: " + id + "\nkind: " + kind + "\n---\n# Evidence\n\n" + body + "\n"
			}
			root := testkit.Vault(t, map[string]string{
				".rhizome/ontology/schema.graphql": `type Host @node(default:true){status:String}
interface Evidence {aoId:String}
type Assertion implements Evidence @node(matches:["evidence AND kind:assertion"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Evidence!] @field(path:"evidence") @references(to:["Evidence"],targetKey:["$fileStem","aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`,
				"model/a.yaml":      "rows: [{id: A, evidence: [a-1, missing]}]\n",
				"model/b.yaml":      "rows: [{id: B, evidence: [a-2]}]\n",
				"evidence/one.md":   evidence("a-1", "assertion", "First."),
				"evidence/two.md":   evidence("a-2", "assertion", "Second."),
				"evidence/loose.md": evidence("a-9", "assertion", "Nobody cites this."),
				"notes/n1.md":       "# One\n",
				"notes/n2.md":       "# Two\n",
			})
			vault := obsidian.VaultDefinition{Root: root, Includes: []string{"model/*.yaml", "evidence/**/*.md", "notes/*.md"}}
			indexer := testkit.NoteMetadataIndexer(t)
			store, err := semdb.Open(filepath.Join(t.TempDir(), "incremental.sqlite"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = store.Close() })
			_, err = syncPathsForTest(t.Context(), indexer, vault, &obsidian.Note{}, store, nil, nil, nil)
			require.NoError(t, err)

			stamp := time.Unix(1900000000, 0)
			write := func(path, content string) {
				full := filepath.Join(root, path)
				require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
				require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
				stamp = stamp.Add(time.Second)
				require.NoError(t, os.Chtimes(full, stamp, stamp))
			}
			edges := func() []string {
				rows, err := store.OntologyEdgesForPaths(t.Context(), []string{"model/a.yaml", "model/b.yaml"}, true, "", 0)
				require.NoError(t, err)
				var out []string
				for _, edge := range rows {
					if edge.RelationName == "evidenced-by" {
						out = append(out, edge.SrcPath+" -> "+edge.DstPath)
					}
				}
				slices.Sort(out)
				return slices.Compact(out)
			}
			require.Equal(t, []string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}, edges())

			for _, step := range []struct {
				name     string
				write    map[string]string
				remove   []string
				assessed int
				edges    []string
			}{
				{"plain note edit", map[string]string{"notes/n1.md": "# One\n\nEdited.\n"}, nil, 1,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"unreferenced target edit", map[string]string{"evidence/loose.md": evidence("a-9", "assertion", "Still nobody.")}, nil, 1,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				// Hosts store the resolved note's root ref, whose byte span moved.
				{"referenced target edit", map[string]string{"evidence/one.md": evidence("a-1", "assertion", "First, longer.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"target key changed", map[string]string{"evidence/loose.md": evidence("a-2", "assertion", "Still nobody.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/one.md"}},
				{"target key restored", map[string]string{"evidence/loose.md": evidence("a-9", "assertion", "Still nobody.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"created target resolves a reference", map[string]string{"evidence/missing.md": evidence("a-5", "assertion", "Found.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/missing.md", "model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"renamed target keeps its key", map[string]string{"evidence/moved.md": evidence("a-2", "assertion", "Second.")}, []string{"evidence/two.md"}, 3,
					[]string{"model/a.yaml -> evidence/missing.md", "model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/moved.md"}},
				{"retyped target", map[string]string{"evidence/one.md": evidence("a-1", "other", "First, longer.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/missing.md", "model/b.yaml -> evidence/moved.md"}},
				{"deleted target", nil, []string{"evidence/missing.md"}, 2,
					[]string{"model/b.yaml -> evidence/moved.md"}},
				// Unchanged targets resolve from their published roots, by stem and by key.
				{"host record block edit", map[string]string{"model/a.yaml": "rows: [{id: A, evidence: [loose, a-2]}]\n"}, nil, 2,
					[]string{"model/a.yaml -> evidence/loose.md", "model/a.yaml -> evidence/moved.md", "model/b.yaml -> evidence/moved.md"}},
			} {
				t.Run(step.name, func(t *testing.T) {
					var changed []string
					for path, content := range step.write {
						write(path, content)
						changed = append(changed, path)
					}
					for _, path := range step.remove {
						require.NoError(t, os.Remove(filepath.Join(root, path)))
					}
					var result *SyncResult
					if noteEdit && len(changed) == 1 && len(step.remove) == 0 {
						result, err = syncNoteEditForTest(t.Context(), indexer, vault, store, changed[0])
					} else {
						result, err = syncPathsForTest(t.Context(), indexer, vault, &obsidian.Note{}, store, nil, changed, step.remove)
					}
					require.NoError(t, err)
					require.Equal(t, step.assessed, result.Assessed, "notes reprojected")
					require.Equal(t, step.edges, edges())
					assertStructuredPublicationConverges(t, indexer, vault, store)
				})
			}
		})
	}
}
