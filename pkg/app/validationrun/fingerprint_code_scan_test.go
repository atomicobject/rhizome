package validationrun

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/codepatterns"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/bmatcuk/doublestar/v4"
	"github.com/stretchr/testify/require"
)

// legacyHashCodeScanFiles is the per-pattern Glob implementation that
// hashCodeScanFiles replaced, and the discovery coderefs.ScanConfigured still
// uses. The fast path must produce its exact digest.
func legacyHashCodeScanFiles(ctx context.Context, h hashWriter, root string, local *repoconfig.LocalConfig, buf []byte) error {
	includes, excludes := repoconfig.NormalizeCodeRefPatterns(*local)
	if len(includes) == 0 {
		writeFingerprintField(h, "code-scan", "none")
		return nil
	}
	seen := make(map[string]struct{})
	var matched []string
	var errs []string
	fsys := os.DirFS(root)
	for _, pattern := range includes {
		if err := ctx.Err(); err != nil {
			return err
		}
		matches, err := doublestar.Glob(fsys, pattern, doublestar.WithFailOnIOErrors())
		if err != nil {
			errs = append(errs, pattern+":"+sanitizeRootError(root, err))
			continue
		}
		for _, match := range matches {
			excluded := false
			for _, excl := range excludes {
				if ok, _ := doublestar.Match(excl, match); ok {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
			if _, ok := seen[match]; ok {
				continue
			}
			seen[match] = struct{}{}
			info, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(match)))
			if statErr != nil {
				errs = append(errs, match+":"+sanitizeRootError(root, statErr))
				continue
			}
			if info.IsDir() || info.Size() > coderefs.MaxFileSizeBytes {
				continue
			}
			matched = append(matched, filepath.ToSlash(match))
		}
	}
	sort.Strings(errs)
	for _, msg := range errs {
		writeFingerprintField(h, "code-scan-err", msg)
	}
	sort.Strings(matched)
	for _, rel := range matched {
		if err := ctx.Err(); err != nil {
			return err
		}
		hashStreamedFile(h, "code-scan", rel, filepath.Join(root, filepath.FromSlash(rel)), root, buf)
	}
	return nil
}

type codeScanHashFunc func(context.Context, hashWriter, string, *repoconfig.LocalConfig, []byte) error

func codeScanDigest(t *testing.T, fn codeScanHashFunc, root string, local *repoconfig.LocalConfig) string {
	t.Helper()
	h := sha256.New()
	require.NoError(t, fn(context.Background(), h, root, local, make([]byte, 32*1024)))
	return fmt.Sprintf("%x", h.Sum(nil))
}

func writeCodeScanFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
	}
}

// newCodeScanFixture builds a tree with excluded subtrees, a directory named
// like a source file, an oversized file, hidden files and, where the platform
// allows, file, directory, outside-root and dangling symlinks.
func newCodeScanFixture(t *testing.T) (root string, symlinks bool) {
	t.Helper()
	root = t.TempDir()
	writeCodeScanFixture(t, root, map[string]string{
		"main.go":                       "package main\n",
		"pkg/a.go":                      "package pkg\n",
		"pkg/a_test.go":                 "package pkg\n",
		"web/app.ts":                    "export const a = 1\n",
		"web/app.tsx":                   "export const b = 2\n",
		"web/x.mjs":                     "export const c = 3\n",
		"src/notes/n.md":                "# n\n",
		"docs/readme.md":                "# readme\n",
		"node_modules/lib/index.ts":     "export {}\n",
		"node_modules/lib/deep/x.go":    "package deep\n",
		"node_modules/lib/deep/y.mjs":   "export {}\n",
		"gen/out.go":                    "package gen\n",
		"gen/sub/kept.go":               "package sub\n",
		"trap.go/inner.go":              "package trap\n",
		".hidden/h.go":                  "package hidden\n",
		"vendor/github.com/x/vendor.go": "package x\n",
	})
	require.NoError(t, os.WriteFile(filepath.Join(root, "big.go"), nil, 0o644))
	require.NoError(t, os.Truncate(filepath.Join(root, "big.go"), coderefs.MaxFileSizeBytes+1))

	outside := t.TempDir()
	writeCodeScanFixture(t, outside, map[string]string{"e.go": "package ext\n"})
	links := map[string]string{
		"linked":                  "pkg",
		"alias.ts":                filepath.Join("web", "app.ts"),
		"dangling.go":             "missing.go",
		"node_modules/.bin/t.ts":  filepath.Join("..", "lib", "index.ts"),
		"ext":                     outside,
		"web/gone":                "nowhere",
		"web/dir-link.go":         filepath.Join("..", "pkg"),
		"node_modules/lib/up-pkg": filepath.Join("..", "..", "pkg"),
	}
	for rel, target := range links {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		if err := os.Symlink(target, abs); err != nil {
			if runtime.GOOS == "windows" {
				return root, false
			}
			require.NoError(t, err)
		}
	}
	return root, true
}

func codeScanTestConfig() *repoconfig.LocalConfig {
	return &repoconfig.LocalConfig{Code: repoconfig.LocalCodeConfig{
		Scan: []string{
			"**/*.go",
			"**/*.ts",
			"**/*.go",
			"**/*_test.go",
			"**/*.{tsx,mjs}",
			"src/**/*.md",
			"**/[",
			"**/readme.md",
		},
		Ignore: []string{"**/node_modules/**", "**/vendor/**", "**/gen/*.go", "web/*.tsx"},
	}}
}

func TestHashCodeScanFilesMatchesPerPatternGlob(t *testing.T) {
	local := codeScanTestConfig()

	t.Run("mixed patterns and symlinks", func(t *testing.T) {
		root, symlinks := newCodeScanFixture(t)
		got := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), got)

		defaults := &repoconfig.LocalConfig{Code: repoconfig.LocalCodeConfig{Scan: codepatterns.DefaultScanGlobs()}}
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, defaults), codeScanDigest(t, hashCodeScanFiles, root, defaults))

		writeCodeScanFixture(t, root, map[string]string{"web/app.ts": "export const a = 9\n"})
		edited := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NotEqual(t, got, edited)
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), edited)

		writeCodeScanFixture(t, root, map[string]string{"node_modules/lib/deep/x.go": "package changed\n"})
		require.Equal(t, edited, codeScanDigest(t, hashCodeScanFiles, root, local))

		if !symlinks {
			return
		}
		require.NoError(t, os.Remove(filepath.Join(root, "dangling.go")))
		require.NoError(t, os.Symlink(filepath.Join("pkg", "a.go"), filepath.Join(root, "dangling.go")))
		relinked := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NotEqual(t, edited, relinked)
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), relinked)
	})

	t.Run("symlink cycle", func(t *testing.T) {
		root, symlinks := newCodeScanFixture(t)
		if !symlinks {
			t.Skip("symlinks unavailable")
		}
		before := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NoError(t, os.Symlink("..", filepath.Join(root, "pkg", "loop")))
		got := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NotEqual(t, before, got, "a cycle fails the walk as it fails Glob")
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), got)
	})

	t.Run("cycle inside excluded subtree", func(t *testing.T) {
		root, symlinks := newCodeScanFixture(t)
		if !symlinks {
			t.Skip("symlinks unavailable")
		}
		before := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NoError(t, os.Symlink(filepath.Join("..", ".."), filepath.Join(root, "node_modules", "lib", "root")))
		got := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NotEqual(t, before, got, "excluded subtrees are still walked, so their errors count")
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), got)
	})

	t.Run("unreadable directory", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not deny reads here")
		}
		root, _ := newCodeScanFixture(t)
		private := filepath.Join(root, "node_modules", "private")
		require.NoError(t, os.MkdirAll(private, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(private, "p.go"), []byte("package p\n"), 0o644))
		before := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NoError(t, os.Chmod(private, 0))
		t.Cleanup(func() { _ = os.Chmod(private, 0o755) })
		got := codeScanDigest(t, hashCodeScanFiles, root, local)
		require.NotEqual(t, before, got)
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), got)
	})

	t.Run("missing root", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "missing")
		require.Equal(t, codeScanDigest(t, legacyHashCodeScanFiles, root, local), codeScanDigest(t, hashCodeScanFiles, root, local))
	})

	t.Run("cancelled", func(t *testing.T) {
		root, _ := newCodeScanFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := hashCodeScanFiles(ctx, sha256.New(), root, local, make([]byte, 32*1024))
		require.ErrorIs(t, err, context.Canceled)
	})
}

type countingFS struct {
	fs.FS
	readDirs int
}

func (c *countingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	c.readDirs++
	return fs.ReadDir(c.FS, name)
}

func (c *countingFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(c.FS, name)
}

func TestGlobEveryDirNamesReadsEachDirectoryOnce(t *testing.T) {
	root, _ := newCodeScanFixture(t)
	globs := codepatterns.DefaultScanGlobs()
	for _, pattern := range globs {
		require.True(t, isEveryDirNamePattern(pattern), pattern)
	}

	legacyFS := &countingFS{FS: os.DirFS(root)}
	want := map[string]struct{}{}
	for _, pattern := range globs {
		matches, err := doublestar.Glob(legacyFS, pattern, doublestar.WithFailOnIOErrors())
		require.NoError(t, err)
		for _, match := range matches {
			want[match] = struct{}{}
		}
	}

	walkFS := &countingFS{FS: os.DirFS(root)}
	matches, err := globEveryDirNames(context.Background(), walkFS, globs)
	require.NoError(t, err)
	got := map[string]struct{}{}
	for _, match := range matches {
		got[match] = struct{}{}
	}
	require.Equal(t, want, got)
	require.Len(t, matches, len(got), "each path is reported once")

	t.Logf("directory reads for %d patterns: per-pattern Glob %d, one walk %d", len(globs), legacyFS.readDirs, walkFS.readDirs)
	require.Equal(t, 2*len(globs)*walkFS.readDirs, legacyFS.readDirs)
}
