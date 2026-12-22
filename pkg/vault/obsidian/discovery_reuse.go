package obsidian

import (
	"io/fs"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/atomicobject/rhizome/pkg/fileio"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
)

// Discovery answers DiscoverFiles for a long-lived process. It repeats the
// walk's ignore and include matching only when something the last walk read
// from disk differs: a directory listing, an ignore file, or where a symlinked
// note resolves. It reads those again on every call, so it needs neither
// filesystem events nor directory timestamps.
type Discovery struct {
	last atomic.Pointer[discoveryWalk]
	walk sync.Mutex
}

// discoveryWalk records everything one walk's answer depends on.
type discoveryWalk struct {
	fs.FS
	cfg      VaultDefinition
	root     string
	files    []string
	listings map[string][]fs.DirEntry
	levels   [][]string // listed directories by depth
	ignores  map[string][]string
	links    map[string]bool
	failed   bool
}

// Files returns the selected note files. Callers must not modify the result.
func (d *Discovery) Files(cfg VaultDefinition) ([]string, error) {
	last := d.last.Load()
	if last != nil && last.current(cfg) {
		return last.files, nil
	}
	d.walk.Lock()
	defer d.walk.Unlock()
	// Another caller may have walked while this one waited.
	if held := d.last.Load(); held != last && held.current(cfg) {
		return held.files, nil
	}
	walk, err := discover(cfg, nil)
	if err != nil {
		return nil, err
	}
	if !walk.failed {
		d.last.Store(walk)
	}
	return walk.files, nil
}

// ReadDir records each listing fs.WalkDir reads.
func (w *discoveryWalk) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(w.FS, name)
	if err != nil {
		w.failed = true
	}
	w.listings[name] = entries
	depth := 0
	if name != "." {
		depth = strings.Count(name, "/") + 1
	}
	if depth == len(w.levels) {
		w.levels = append(w.levels, nil)
	}
	w.levels[depth] = append(w.levels[depth], name)
	return entries, err
}

// readIgnore reads each ignore file once per walk, for both matchers.
func (w *discoveryWalk) readIgnore(rel string) []string {
	lines, ok := w.ignores[rel]
	if !ok {
		lines = readIgnoreFile(w.root, rel)
		w.ignores[rel] = lines
	}
	return lines
}

func readIgnoreFile(root, rel string) []string {
	return ignore.ReadLines(filepath.Join(root, filepath.FromSlash(rel)))
}

// dropListedAbsences forgets missing ignore files that a recorded listing also
// lacks, because creating one changes that listing. A file deleted after the
// walk read it stays recorded: its rules shaped the answer.
func (w *discoveryWalk) dropListedAbsences() {
	for rel, lines := range w.ignores {
		entries, listed := w.listings[path.Dir(rel)]
		if lines == nil && listed && !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return strings.EqualFold(e.Name(), path.Base(rel)) }) {
			delete(w.ignores, rel)
		}
	}
}

// current checks each directory only after its parent, and ignore files last,
// so a directory replaced by a symlink is never followed.
func (w *discoveryWalk) current(cfg VaultDefinition) bool {
	if !reflect.DeepEqual(cfg, w.cfg) || discoveryRoot(cfg) != w.root {
		return false
	}
	for _, dirs := range w.levels {
		if fileio.Each(len(dirs), func(i int) error {
			now, err := fs.ReadDir(w.FS, dirs[i])
			if err == nil && !slices.EqualFunc(w.listings[dirs[i]], now, sameEntry) {
				err = fs.ErrInvalid
			}
			return err
		}) != nil {
			return false
		}
	}
	for rel, lines := range w.ignores {
		if !slices.Equal(readIgnoreFile(w.root, rel), lines) {
			return false
		}
	}
	for rel, inside := range w.links {
		if _, stays := SymlinkTargetInside(w.root, rel); stays != inside {
			return false
		}
	}
	return true
}

func sameEntry(a, b fs.DirEntry) bool { return a.Name() == b.Name() && a.Type() == b.Type() }

// discoveryRoot resolves the directory a walk of cfg starts from.
func discoveryRoot(cfg VaultDefinition) string {
	root := cfg.Path
	if cfg.IsCollection() {
		root = cfg.Root
	}
	if root == "" {
		return ""
	}
	root = filepath.Clean(root)
	if vaultPaths, _ := paths.NewVaultPaths(root); vaultPaths.Root() != "" {
		return vaultPaths.Root()
	}
	return root
}
