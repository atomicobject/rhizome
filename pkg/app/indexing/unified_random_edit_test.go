package indexing

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomEditSchema = `type Project @node(paths: ["notes/**/*.md"]) {
  name: String!
  priority: Int
  peer: Project @link
  peers: [Project!] @link(inverse: "peers")
}
type Decision @node(matches: ["tag:decision"]) { title: String about: Project @link %s }
type Todo implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#todo", paths: ["notes/**/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  about: Project @link
}
`

// TestRandomBatchEditsMatchFreshIndex indexes a small vault after each of
// several random edits, adds, renames and deletes, including schema and
// configuration changes, and requires the result a first index of the same
// files gives. RZM_RANDOM_EDIT_SEEDS=200 searches further.
func TestRandomBatchEditsMatchFreshIndex(t *testing.T) {
	seeds, first := 6, 0
	if value := os.Getenv("RZM_RANDOM_EDIT_SEEDS"); value != "" {
		var err error
		seeds, err = strconv.Atoi(value)
		require.NoError(t, err)
		if from := os.Getenv("RZM_RANDOM_EDIT_FROM"); from != "" {
			first, err = strconv.Atoi(from)
			require.NoError(t, err)
		}
	}
	for seed := first; seed < first+seeds; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			t.Parallel()
			v := newRandomVault(t, uint64(seed))
			v.index(v.root)
			var log []string
			for step := range 5 {
				for range 1 + v.rng.IntN(3) {
					log = append(log, fmt.Sprintf("%d: %s", step, v.change()))
				}
				got := v.index(v.root)
				fresh := t.TempDir()
				v.copyTo(fresh)
				want := v.index(fresh)
				for name, rows := range want {
					assert.Equal(t, rows, got[name], "table %s", name)
				}
				if t.Failed() {
					t.Fatalf("after\n%s", strings.Join(log, "\n"))
				}
			}
		})
	}
}

type randomVault struct {
	t     *testing.T
	rng   *rand.Rand
	root  string
	added int
}

func newRandomVault(t *testing.T, seed uint64) *randomVault {
	v := &randomVault{t: t, rng: rand.New(rand.NewPCG(seed, 1)), root: t.TempDir()}
	// Vaults without code or without a schema take shortcuts the others cannot.
	v.write(".rhizome/config.yml", fmt.Sprintf("notes:\n  includes: [\"notes/**/*.md\"]\n  links: both\ncode:\n  enabled: %t\n  goRoots: [src]\nnoteEmbeddings:\n  enabled: true\n  provider: test\n  model: test\n  dimensions: 8\ncodeEmbeddings:\n  enabled: true\n  provider: test\n  model: test\n  dimensions: 8\n", seed%2 == 0))
	if seed%3 > 0 {
		v.write(".rhizome/ontology/schema.graphql", fmt.Sprintf(randomEditSchema, ""))
	}
	v.write("go.mod", "module example.com/workload\n\ngo 1.24\n")
	v.write("src/unit.go", v.code())
	// The index drops its vector tables with the last item, and the snapshot reads
	// them, so one note with an item stays.
	v.write("notes/fixed.md", "---\nname: Fixed\n---\n# Fixed\n\n- [ ] Task #todo ^b2\n")
	for range 6 {
		v.write(v.newPath(), v.note())
	}
	return v
}

func (v *randomVault) write(path, content string) {
	v.t.Helper()
	abs := filepath.Join(v.root, path)
	require.NoError(v.t, os.MkdirAll(filepath.Dir(abs), 0o755))
	require.NoError(v.t, os.WriteFile(abs, []byte(content), 0o600))
}

func (v *randomVault) pick(options ...string) string { return options[v.rng.IntN(len(options))] }

func (v *randomVault) newPath() string {
	v.added++
	// Few names, so a new note can take one a deleted note or a broken link had.
	return v.pick("notes/", "notes/", "notes/sub/") + fmt.Sprintf("n%d.md", v.rng.IntN(9))
}

func (v *randomVault) notes() []string {
	var found []string
	require.NoError(v.t, filepath.WalkDir(filepath.Join(v.root, "notes"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			rel, relErr := filepath.Rel(v.root, path)
			found, err = append(found, filepath.ToSlash(rel)), relErr
		}
		return err
	}))
	return found
}

func (v *randomVault) link() string {
	name := fmt.Sprintf("n%d", v.rng.IntN(9))
	return v.pick("[["+name+"]]", "[["+name+"|label]]", "[["+name+"#Details]]", "[["+name+"#^b1]]", "[[Alias "+name+"]]", "[md]("+name+".md)")
}

func (v *randomVault) note() string {
	var b strings.Builder
	b.WriteString("---\n")
	if v.rng.IntN(5) > 0 {
		fmt.Fprintf(&b, "name: Name %d\n", v.rng.IntN(4))
	}
	if v.rng.IntN(2) == 0 {
		fmt.Fprintf(&b, "priority: %s\n", v.pick("1", "2", "high"))
	}
	if v.rng.IntN(2) == 0 {
		fmt.Fprintf(&b, "peer: \"[[n%d]]\"\n", v.rng.IntN(9))
	}
	if v.rng.IntN(3) == 0 {
		fmt.Fprintf(&b, "peers: [\"[[n%d]]\", \"[[n%d]]\"]\n", v.rng.IntN(9), v.rng.IntN(9))
	}
	if v.rng.IntN(3) == 0 {
		fmt.Fprintf(&b, "aliases: [Alias n%d]\n", v.rng.IntN(9))
	}
	if v.rng.IntN(4) == 0 {
		b.WriteString("tags: [decision]\n")
	}
	fmt.Fprintf(&b, "---\n# Title %d\n\nText %s.%s\n\n## %s\n\nSee %s and `Unit`.\n", v.rng.IntN(4), v.link(), v.pick("", " ^b1"), v.pick("Details", "Other"), v.link())
	if v.rng.IntN(2) == 0 {
		fmt.Fprintf(&b, "\n- [%s] Task #todo%s\n  about:: %s\n", v.pick(" ", "x"), v.pick("", " ^b2"), v.link())
	}
	return b.String()
}

func (v *randomVault) code() string {
	return fmt.Sprintf("package src\n\n// Unit follows [[n%d]].\nfunc Unit(value int) int { return value + %d }\n", v.rng.IntN(9), v.rng.IntN(5))
}

// change makes one random edit and describes it.
func (v *randomVault) change() string {
	op := v.rng.IntN(12)
	notes := slices.DeleteFunc(v.notes(), func(path string) bool { return path == "notes/fixed.md" })
	if len(notes) == 0 {
		op, notes = 5, []string{""}
	}
	path := notes[v.rng.IntN(len(notes))]
	abs := filepath.Join(v.root, path)
	switch op {
	case 0, 1:
		content, err := os.ReadFile(abs)
		require.NoError(v.t, err)
		v.write(path, string(content)+"\nMore text.\n")
		return "append to " + path
	case 2, 3, 4:
		v.write(path, v.note())
		return "rewrite " + path
	case 5, 6:
		added := v.newPath()
		v.write(added, v.note())
		return "add " + added
	case 7:
		moved := v.newPath()
		require.NoError(v.t, os.MkdirAll(filepath.Dir(filepath.Join(v.root, moved)), 0o755))
		require.NoError(v.t, os.Rename(abs, filepath.Join(v.root, moved)))
		return "rename " + path + " to " + moved
	case 8:
		require.NoError(v.t, os.Remove(abs))
		return "delete " + path
	case 9:
		require.NoError(v.t, os.Chtimes(abs, time.Now(), time.Now().Add(-time.Hour)))
		return "touch " + path
	case 10:
		extra := v.pick("", "status: String", "status: String!")
		v.write(".rhizome/ontology/schema.graphql", fmt.Sprintf(randomEditSchema, extra))
		return "schema with " + strconv.Quote(extra)
	default:
		if v.rng.IntN(2) == 0 {
			v.write("src/unit.go", v.code())
			return "edit code"
		}
		config, err := repoconfig.LoadLocalConfig(v.root)
		require.NoError(v.t, err)
		config.Notes.Excludes = nil
		if v.rng.IntN(2) == 0 {
			config.Notes.Excludes = []string{"notes/n0.md", "notes/sub/n1.md"}
		}
		require.NoError(v.t, repoconfig.SaveLocalConfig(v.root, *config))
		return fmt.Sprintf("exclude %v", config.Notes.Excludes)
	}
}

func (v *randomVault) copyTo(root string) {
	v.t.Helper()
	for _, part := range []string{".rhizome/config.yml", ".rhizome/ontology", "go.mod", "src", "notes"} {
		require.NoError(v.t, filepath.WalkDir(filepath.Join(v.root, part), func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) && part == ".rhizome/ontology" {
				return nil
			}
			if err != nil || entry.IsDir() {
				return err
			}
			rel, err := filepath.Rel(v.root, path)
			if err != nil {
				return err
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(root, rel), content, 0o600)
		}))
	}
}

func (v *randomVault) index(root string) map[string][]string {
	v.t.Helper()
	ctx := v.t.Context()
	definition, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(v.t, err)
	require.NoError(v.t, runUnifiedCoreForTest(v.t, ctx, UnifiedOptions{
		VaultPath: root, VaultDef: definition, NoteMetadata: testkit.NoteMetadataIndexer(v.t), SkipConfigPersistence: true,
	}))
	store, closeStore, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadWrite})
	require.NoError(v.t, err)
	defer closeStore()
	snapshot, err := canonicalWorkloadSnapshot(v.t, ctx, store, root)
	require.NoError(v.t, err)
	require.NoError(v.t, addPublishedValidationSnapshot(v.t, ctx, store, root, snapshot))
	return snapshot
}
