package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func runConfigAddNoteIncludes(t *testing.T, dir string, args ...string) ([]string, error) {
	t.Helper()
	app := newRootCommand(commandEnv{Getwd: func() (string, error) { return dir, nil }, Config: testkit.Env(t)})
	var stdout, stderr bytes.Buffer
	app.SetOut(&stdout)
	app.SetErr(&stderr)
	app.SilenceUsage, app.SilenceErrors = true, true
	app.SetArgs(append([]string{"config", "add-note-includes"}, args...))
	if err := app.ExecuteContext(context.Background()); err != nil {
		return nil, err
	}
	var result struct{ Added []string }
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result), stdout.String())
	return result.Added, nil
}

// Module scripts append the includes they computed from a folder inside the repository.
func TestConfigAddNoteIncludesAppendsFromTheWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome/config.yml"), []byte("notes:\n  includes: [\"docs/**/*.md\"]\n"), 0o644))
	added, err := runConfigAddNoteIncludes(t, filepath.Join(root, "notes"), ".kb/curation/*.md", "docs/**/*.md")
	require.NoError(t, err)
	require.Equal(t, []string{".kb/curation/*.md"}, added)
	added, err = runConfigAddNoteIncludes(t, root, ".kb/curation/*.md")
	require.NoError(t, err)
	require.Equal(t, []string{}, added)
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"docs/**/*.md", ".kb/curation/*.md"}, cfg.Notes.Includes)
	_, err = runConfigAddNoteIncludes(t, root, "../outside/*.md")
	require.ErrorContains(t, err, "repository-relative glob")
}

// The config writer cannot keep YAML anchors and aliases, so the command
// refuses to rewrite such a file instead of saving one that no longer loads.
func TestConfigAddNoteIncludesRefusesAConfigWithAnchors(t *testing.T) {
	for name, config := range map[string]string{
		"alias in an unknown field": "notes:\n  includes: [\"**/*.md\"]\n  excludes: &archive [\"archive/**\"]\nshared:\n  archived: *archive\n",
		"alias in a known field":    "notes:\n  includes: [\"**/*.md\"]\n  excludes: &archive [\"archive/**\"]\ncode:\n  excludes: *archive\n",
		"merge key":                 "defaults: &notes\n  links: wikilinks\nnotes:\n  <<: *notes\n  includes: [\"**/*.md\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, ".rhizome/config.yml")
			require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
			require.NoError(t, os.WriteFile(file, []byte(config), 0o644))
			_, err := runConfigAddNoteIncludes(t, root, ".kb/curation/*.md")
			require.ErrorContains(t, err, "anchors or aliases")
			after, err := os.ReadFile(file)
			require.NoError(t, err)
			require.Equal(t, config, string(after), "the file is untouched")
			_, err = repoconfig.LoadLocalConfig(root)
			require.NoError(t, err)
			added, err := runConfigAddNoteIncludes(t, root, "**/*.md")
			require.NoError(t, err, "nothing to add needs no rewrite")
			require.Empty(t, added)
		})
	}
}
