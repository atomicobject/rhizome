package desktop

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	"github.com/stretchr/testify/require"
)

// previewFolder writes files, keyed by slash path, into a new trusted folder.
func previewFolder(t *testing.T, s *Service, files map[string]string) string {
	t.Helper()
	folder, err := repositorytrust.CanonicalCheckout(t.TempDir())
	require.NoError(t, err)
	for name, content := range files {
		target := filepath.Join(folder, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
		require.NoError(t, os.WriteFile(target, []byte(content), 0o644))
	}
	_, err = s.Trust(folder)
	require.NoError(t, err)
	return folder
}

func previewNote(t *testing.T, result PreviewResult, path string) PreviewNote {
	t.Helper()
	for _, note := range result.Notes {
		if note.Path == path {
			return note
		}
	}
	t.Fatalf("no note %s in %+v", path, result.Notes)
	return PreviewNote{}
}

func tree(t *testing.T, folder string) []string {
	t.Helper()
	var paths []string
	require.NoError(t, filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		require.NoError(t, err)
		// Windows directory entries can report a delayed timestamp after
		// fixture creation. Compare the tree and the files themselves.
		if d.IsDir() {
			paths = append(paths, p+"/")
			return nil
		}
		data, err := os.ReadFile(p)
		require.NoError(t, err)
		info, err := os.Stat(p)
		require.NoError(t, err)
		paths = append(paths, fmt.Sprintf("%s %s %s %q", p, info.Mode(), info.ModTime(), data))
		return nil
	}))
	return paths
}

func TestPreviewRequiresTrustBeforeReadingNotes(t *testing.T) {
	s := testService(t)
	folder, err := repositorytrust.CanonicalCheckout(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "README.md"), []byte("# Birdlog\n"), 0o644))

	response := s.Handle(context.Background(), Request{Protocol: Protocol, Operation: "preview", Folder: folder})
	require.NotNil(t, response.Error)
	require.Equal(t, "trust_required", response.Error.Code)
	require.Empty(t, response.Result.(PreviewResult).Notes)

	_, err = s.Trust(folder)
	require.NoError(t, err)
	response = s.Handle(context.Background(), Request{Protocol: Protocol, Operation: "preview", Folder: folder})
	require.Nil(t, response.Error)
	require.Equal(t, "Birdlog", previewNote(t, response.Result.(PreviewResult), "README.md").Title)
}

func TestPreviewLinksNotesToNotesAndLocalCode(t *testing.T) {
	s := testService(t)
	folder := previewFolder(t, s, map[string]string{
		"docs/sync-design.md": "---\ntitle: Sync design\n---\nKeep the newest edit. See [merge](../app/sync/merge.ts#L3), " +
			"[[photo-retries]], [the data model](/docs/data%20model.md), and [the site](https://example.com).\n",
		"docs/notes/photo-retries.md": "# Photo retries\n\nRetry after five seconds.\n",
		"docs/data model.md":          "No heading here.\n",
		"app/sync/merge.ts":           "line one\nline two\nexport function mergeSighting() {\n  return local\n}\n",
	})
	before := tree(t, folder)

	result, err := s.Preview(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.Equal(t, folder, result.Root)
	require.False(t, result.Truncated)
	require.Len(t, result.Notes, 3)

	note := previewNote(t, result, "docs/sync-design.md")
	require.Equal(t, "Sync design", note.Title)
	require.True(t, strings.HasPrefix(note.Text, "Keep the newest edit."), note.Text)
	require.Equal(t, []PreviewLink{
		{Path: "app/sync/merge.ts", Kind: "code", Line: 3, Snippet: "export function mergeSighting() {\n  return local\n}"},
		{Path: "docs/notes/photo-retries.md", Kind: "note"},
		{Path: "docs/data model.md", Kind: "note"},
	}, note.Links)
	require.Equal(t, "Photo retries", previewNote(t, result, "docs/notes/photo-retries.md").Title)
	require.Equal(t, "data model", previewNote(t, result, "docs/data model.md").Title)

	require.Equal(t, before, tree(t, folder), "preview must not change the project")
	require.NoDirExists(t, s.stateDir)
}

func TestPreviewNeverExposesHiddenIgnoredSecretOrOutsideFiles(t *testing.T) {
	s := testService(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	require.NoError(t, os.WriteFile(outside, []byte("# Outside\nprivate\n"), 0o644))
	folder := previewFolder(t, s, map[string]string{
		".gitignore":        "private/\n",
		".env":              "TOKEN=synthetic\n",
		"credentials.md":    "# Private credentials\n",
		".hidden/note.md":   "# Hidden\n",
		"private/plan.md":   "# Private plan\n",
		"private/config.ts": "const private = true\n",
		"deploy.pem":        "synthetic key\n",
		"logo.png":          "\x89PNG\x00\x01",
		"ok.ts":             "export const ok = true\n",
		"readme.md": "# Readme\n[env](.env) [hidden](.hidden/note.md) [plan](private/plan.md) [config](private/config.ts) " +
			"[key](deploy.pem) [logo](logo.png) [up](../outside.md) [abs](" + outside + ") [link](escape.ts) [[escape-note]] [dir](escape-dir/outside.md) [missing](gone.ts) [ok](ok.ts)\n",
	})
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Symlink(outside, filepath.Join(folder, "escape-note.md")))
		require.NoError(t, os.Symlink(outside, filepath.Join(folder, "escape.ts")))
		require.NoError(t, os.Symlink(filepath.Dir(outside), filepath.Join(folder, "escape-dir")))
	}

	result, err := s.Preview(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.Equal(t, "readme.md", result.Notes[0].Path)
	require.Equal(t, []PreviewLink{{Path: "ok.ts", Kind: "code", Line: 1, Snippet: "export const ok = true"}}, result.Notes[0].Links)
}

func TestPreviewBoundsWhatItReturns(t *testing.T) {
	s := testService(t)
	files := map[string]string{"big.md": "# Big\n" + strings.Repeat("é", previewMaxTextBytes)}
	for i := range previewMaxNotes + 5 {
		files[fmt.Sprintf("notes/n%03d.md", i)] = "# Note\n"
	}
	result, err := s.Preview(context.Background(), Request{Folder: previewFolder(t, s, files)})
	require.NoError(t, err)
	require.True(t, result.Truncated)
	require.Len(t, result.Notes, previewMaxNotes)
	big := previewNote(t, result, "big.md")
	require.True(t, big.Clipped)
	require.LessOrEqual(t, len(big.Text), previewMaxTextBytes)
	require.True(t, strings.HasSuffix(big.Text, "é"), "text is cut on a character boundary")
}

func TestPreviewRejectsUnsafeIgnoreFilesBeforeShowingNotes(t *testing.T) {
	for _, name := range []string{".rhizome/ignore", ".obsidianignore", ".gitignore", "docs/.gitignore"} {
		t.Run(name, func(t *testing.T) {
			dir := previewFolder(t, testService(t), map[string]string{
				"public.md": "# Public", "docs/example.md": "# Private", name: strings.Repeat(" ", previewMaxFileBytes+1) + "\nexample.md\n",
			})
			result, err := scanPreview(context.Background(), dir)
			if name == "docs/.gitignore" {
				require.NoError(t, err)
				require.True(t, result.Truncated)
				require.Len(t, result.Notes, 1)
				require.Equal(t, "public.md", result.Notes[0].Path)
				return
			}
			code(t, err, "preview_failed")
			require.Empty(t, result.Notes)
		})
	}
}

func TestPreviewReportsUnreadableSubtreesAndRoot(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix permission enforcement")
	}
	dir := previewFolder(t, testService(t), map[string]string{"docs/note.md": "# Test"})
	for _, name := range []string{"docs", "."} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name)
			require.NoError(t, os.Chmod(p, 0o111))
			t.Cleanup(func() { require.NoError(t, os.Chmod(p, 0o755)) })
			result, err := scanPreview(context.Background(), dir)
			if name == "." {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.True(t, result.Truncated)
			}
			require.Empty(t, result.Notes)
		})
	}
}

func TestPreviewDoesNotSubstituteUnrelatedLinesOrHidePartialConnections(t *testing.T) {
	files := map[string]string{"large.ts": "line one\n" + strings.Repeat("x", previewMaxFileBytes) + "\nline three\n"}
	var note strings.Builder
	note.WriteString("# Example\n[definition](large.ts#L3)\n")
	for i := range previewMaxLinks {
		name := fmt.Sprintf("file%d.ts", i)
		files[name] = "const x = 1"
		fmt.Fprintf(&note, "[link](%s)\n", name)
	}
	files["example.md"] = note.String()
	result, err := scanPreview(context.Background(), previewFolder(t, testService(t), files))
	require.NoError(t, err)
	got := previewNote(t, result, "example.md")
	require.Len(t, got.Links, previewMaxLinks)
	require.True(t, got.LinksClipped)
	require.Equal(t, 3, got.Links[0].Line)
	require.Empty(t, got.Links[0].Snippet)
}

func TestPreviewReportsAFolderWithoutNotesAndAMissingFolder(t *testing.T) {
	s := testService(t)
	result, err := s.Preview(context.Background(), Request{Folder: previewFolder(t, s, map[string]string{"main.go": "package main\n"})})
	require.NoError(t, err)
	require.NotNil(t, result.Notes)
	require.Empty(t, result.Notes)

	_, err = s.Preview(context.Background(), Request{Folder: filepath.Join(t.TempDir(), "gone")})
	code(t, err, "folder_missing")
}
