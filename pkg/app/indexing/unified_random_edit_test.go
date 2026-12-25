package indexing

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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

var configIdentity = regexp.MustCompile(`"configIdentity":"[^"]*",`)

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

// Only a complete walk retires these paths. Looking each one up by its old name does not.
func TestReplacedLinkTargetMatchesFreshIndex(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "Target.md")
	require.NoError(t, os.WriteFile(outside, []byte("# Outside"), 0o600))
	if err := os.Symlink(outside, outside+".link"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for name, replace := range map[string]func(folder, target string) error{
		"case-only rename": func(_, target string) error {
			return os.Rename(target, filepath.Join(filepath.Dir(target), "target.md"))
		},
		"link out of the vault": func(_, target string) error { return errors.Join(os.Remove(target), os.Symlink(outside, target)) },
		"link to itself":        func(_, target string) error { return errors.Join(os.Remove(target), os.Symlink("Target.md", target)) },
		"folder link out of the vault": func(folder, _ string) error {
			return errors.Join(os.RemoveAll(folder), os.Symlink(filepath.Dir(outside), folder))
		},
		"file in place of the folder": func(folder, _ string) error {
			return errors.Join(os.RemoveAll(folder), os.WriteFile(folder, []byte("a file"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := newRandomVault(t, 1)
			v.write("notes/dir/Target.md", "---\nname: Target\n---\n# Target\n")
			// Enough unrelated notes that the index does not fall back to complete work.
			for i := range 16 {
				v.write(fmt.Sprintf("notes/other%d.md", i), fmt.Sprintf("---\nname: Other %d\n---\n# Other\n", i))
			}
			v.write("notes/source.md", "---\nname: Source\npeer: \"[[Target]]\"\n---\n# Source\n\nSee [[Target]].\n")
			v.index(v.root)
			folder := filepath.Join(v.root, "notes/dir")
			require.NoError(t, replace(folder, filepath.Join(folder, "Target.md")))
			fresh := t.TempDir()
			v.copyTo(fresh)
			require.Equal(t, v.index(fresh), v.index(v.root))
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
	require.NoError(v.t, os.WriteFile(v.clear(path), []byte(content), 0o600))
}

// clear makes the path writable where an earlier change left a link, or a file
// in place of its folder.
func (v *randomVault) clear(path string) string {
	v.t.Helper()
	abs := filepath.Join(v.root, path)
	if info, err := os.Lstat(filepath.Dir(abs)); err == nil && !info.IsDir() {
		require.NoError(v.t, os.Remove(filepath.Dir(abs)))
	}
	require.NoError(v.t, os.MkdirAll(filepath.Dir(abs), 0o755))
	if info, err := os.Lstat(abs); err == nil && !info.Mode().IsRegular() {
		require.NoError(v.t, os.Remove(abs))
	}
	return abs
}

// symlink leaves nothing at path where the system does not allow links.
func (v *randomVault) symlink(target, path string) {
	if err := os.Symlink(target, path); runtime.GOOS != "windows" {
		require.NoError(v.t, err)
	}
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
		if err == nil && entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".md") {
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
	op := v.rng.IntN(15)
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
		require.NoError(v.t, os.Rename(abs, v.clear(moved)))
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
	case 11:
		recased := filepath.Join(filepath.Dir(path), strings.ToUpper(filepath.Base(path)[:1])+filepath.Base(path)[1:])
		require.NoError(v.t, os.Rename(abs, filepath.Join(v.root, recased)))
		return "change the case of " + path
	case 12:
		outside := filepath.Join(v.t.TempDir(), "outside.md")
		require.NoError(v.t, os.WriteFile(outside, []byte("# Outside"), 0o600))
		target := v.pick(filepath.Base(path), outside, outside+".missing")
		require.NoError(v.t, os.Remove(abs))
		v.symlink(target, abs)
		return "replace " + path + " with a link to " + target
	case 13:
		sub := filepath.Join(v.root, "notes/sub")
		require.NoError(v.t, os.RemoveAll(sub))
		if v.rng.IntN(2) == 0 {
			require.NoError(v.t, os.WriteFile(sub, []byte("a file"), 0o600))
			return "replace notes/sub with a file"
		}
		v.symlink(v.t.TempDir(), sub)
		return "replace notes/sub with a link out of the vault"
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
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
				return err
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				target, err := os.Readlink(path)
				if err != nil {
					return err
				}
				return os.Symlink(target, filepath.Join(root, rel))
			}
			content, err := os.ReadFile(path)
			if err != nil {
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
	// This digest covers the stored form of an empty issue list, which is [] after
	// the last issue goes and null in a first index.
	for _, table := range []string{"validation", "published-validation"} {
		for i, row := range snapshot[table] {
			snapshot[table][i] = configIdentity.ReplaceAllString(row, "")
		}
	}
	return snapshot
}
