package ignore

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// SelectionIgnoreDigest hashes the effective ignore inputs loaded by the
// unified ignore matcher: .rhizome/ignore, .obsidianignore, and every root or
// nested .gitignore in non-ignored directories (including include-boundary
// subtrees). Live ownership selection uses it to detect ignore-rule changes.
func SelectionIgnoreDigest(vaultPath string, userExcludes []string) string {
	root := filepath.Clean(vaultPath)
	if vp, err := paths.NewVaultPaths(root); err == nil && vp.Root() != "" {
		root = vp.Root()
	}
	sum := sha256.New()
	writePart := func(s string) {
		_, _ = sum.Write([]byte(strconv.Itoa(len(s))))
		_, _ = sum.Write([]byte{':'})
		_, _ = sum.Write([]byte(s))
		_, _ = sum.Write([]byte{0})
	}
	writeFile := func(rel string, abs string) {
		writePart(rel)
		data, err := os.ReadFile(abs)
		if err != nil {
			writePart("missing")
			return
		}
		writePart("present")
		writePart(string(data))
	}
	writePart("ignore-v2")
	writeFile(".rhizome/ignore", filepath.Join(root, ".rhizome", "ignore"))
	writeFile(".obsidianignore", filepath.Join(root, ".obsidianignore"))

	matcher := LoadUnifiedMatcher(root, userExcludes)
	var gitignores []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == ".rhizome" {
				return filepath.SkipDir
			}
			if matcher != nil && matcher.IsIgnoredShallow(relSlash, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == ".gitignore" {
			gitignores = append(gitignores, relSlash)
		}
		return nil
	})
	sort.Strings(gitignores)
	writePart(strconv.Itoa(len(gitignores)))
	for _, rel := range gitignores {
		writeFile(rel, filepath.Join(root, filepath.FromSlash(rel)))
	}
	return hex.EncodeToString(sum.Sum(nil))
}
