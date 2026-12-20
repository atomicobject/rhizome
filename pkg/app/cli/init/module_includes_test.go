package init

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestModuleIncludesPreserveExistingRulesAndUnrelatedConfiguration(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "notes:\n  includes: [docs/**/*.md]\ncustom: keep-me\n")
	writeFixtureFile(t, root, ".kb/curation/_conflicts.md", "# Conflicts")
	require.NoError(t, ensureModuleIncludes(t, context.Background(), root, []string{".kb/curation/_conflicts.md"}))
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"docs/**/*.md", ".kb/curation/_conflicts.md"}, cfg.Notes.Includes)
	data, err := os.ReadFile(filepath.Join(root, ".rhizome/config.yml"))
	require.NoError(t, err)
	require.Contains(t, string(data), "custom: keep-me")
	require.NoError(t, ensureModuleIncludes(t, context.Background(), root, []string{".kb/curation/_conflicts.md"}))
	after, err := os.ReadFile(filepath.Join(root, ".rhizome/config.yml"))
	require.NoError(t, err)
	require.Equal(t, data, after)
	require.Error(t, ensureModuleIncludes(t, context.Background(), root, []string{"../outside"}))
}

func TestModuleIncludesRefreshUntouchedGuidanceAndPreserveUserProse(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "notes:\n  includes: [docs/**/*.md]\n")
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	section, err := renderRhizomeMd(*cfg)
	require.NoError(t, err)
	existing := "# Team preferences\nKeep my prose.\n\n" + buildManagedRhizomeBlock(section) + "\n\n" + buildManagedTemplateBlock("local", "Keep my starter.") + "\n"
	writeFixtureFile(t, root, "AGENTS.md", existing)
	record, _ := loadGeneratedFiles(root)
	record.recordWritten("AGENTS.md#rhizome", contentFingerprint([]byte(section)))
	require.NoError(t, record.save(root))
	writeFixtureFile(t, root, ".kb/curation/_conflicts.md", "# Conflicts")
	require.NoError(t, ensureModuleIncludes(t, context.Background(), root, []string{".kb/curation/_conflicts.md"}))
	data, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	require.NoError(t, err)
	require.Contains(t, string(data), "Keep my prose.")
	require.Contains(t, string(data), "Keep my starter.")
	require.Contains(t, string(data), ".kb/curation/_conflicts.md")
	body, _ := managedBlockBody(string(data), "rhizome")
	record, _ = loadGeneratedFiles(root)
	require.Equal(t, contentFingerprint([]byte(body)), record.Written["AGENTS.md#rhizome"])
}

func TestModuleIncludesAdmitDeclaredSourcesBeforeTheyExist(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "{}\n")
	const source = "artifacts/_assets/_model/api.yaml"
	require.NoError(t, ensureModuleIncludes(t, t.Context(), root, []string{"artifacts/_assets/walkthrough.html", source}))
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"**/*.md", source}, cfg.Notes.Includes)
	require.NoFileExists(t, filepath.Join(root, source))
}

func TestMissingModuleSourcesCannotEscapeThroughExistingSymlink(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "{}\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "outside")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	require.ErrorContains(t, ensureModuleIncludes(t, t.Context(), root, []string{"outside/missing.yaml"}), "escapes repository")
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Empty(t, cfg.Notes.Includes)
}

func ensureModuleIncludes(t *testing.T, ctx context.Context, root string, sources []string) error {
	t.Helper()
	formats, err := builtin.NewRegistry()
	require.NoError(t, err)
	return EnsureModuleSourceIncludes(ctx, root, sources, formats)
}

func TestModuleIncludesRespectProviderOwnership(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "notes:\n  includes: [\"**/*\"]\n")
	require.NoError(t, ensureModuleIncludes(t, t.Context(), root, []string{"notes/README.MD", "model/config.yaml"}))
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"**/*", "model/config.yaml"}, cfg.Notes.Includes)
}

func TestModuleIncludesPreserveBraceAdmission(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const config = "notes:\n  includes:\n    - \"artifacts/_assets/_model/*.{yaml,yml}\"\n"
	writeFixtureFile(t, root, ".rhizome/config.yml", config)
	require.NoError(t, ensureModuleIncludes(t, t.Context(), root, []string{"artifacts/_assets/_model/items.yaml"}))
	data, err := os.ReadFile(filepath.Join(root, ".rhizome/config.yml"))
	require.NoError(t, err)
	require.Equal(t, config, string(data))
}

func TestModuleIncludesPreflightAllGuidanceBeforeWriting(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "notes:\n  includes: [docs/**/*.md]\n")
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	section, err := renderRhizomeMd(*cfg)
	require.NoError(t, err)
	writeFixtureFile(t, root, "AGENTS.md", buildManagedRhizomeBlock(section)+"\n")
	writeFixtureFile(t, root, "CLAUDE.md", managedRhizomeBlockStart+"\nbroken fence\n")
	record, _ := loadGeneratedFiles(root)
	record.recordWritten("AGENTS.md#rhizome", contentFingerprint([]byte(section)))
	require.NoError(t, record.save(root))
	before := map[string][]byte{}
	for _, name := range []string{".rhizome/config.yml", ".rhizome/generated-files.yml", "AGENTS.md", "CLAUDE.md"} {
		before[name], err = os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
	}
	require.ErrorContains(t, ensureModuleIncludes(t, t.Context(), root, []string{".kb/curation/report.md"}), "malformed managed block in CLAUDE.md")
	for name, content := range before {
		after, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		require.Equal(t, content, after, name+" must not change after a failed preflight")
	}
	writeFixtureFile(t, root, "CLAUDE.md", buildManagedRhizomeBlock(section)+"\n")
	require.NoError(t, ensureModuleIncludes(t, t.Context(), root, []string{".kb/curation/report.md"}))
	record, _ = loadGeneratedFiles(root)
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		body, ok := managedBlockBody(string(data), "rhizome")
		require.True(t, ok)
		require.Contains(t, body, ".kb/curation/report.md")
		require.Equal(t, contentFingerprint([]byte(body)), record.Written[name+"#rhizome"])
	}
}

// A module's computed include patterns append through the locked configuration writer: the
// list a merge key supplies keeps its entries, the file keeps its mode, and a second run adds nothing.
func TestAddNoteIncludesKeepsTheEffectiveListAndConverges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "notes:\n  <<: {includes: [\"public/**/*.md\"]}\n  links: wikilinks\n")
	file := filepath.Join(root, ".rhizome/config.yml")
	require.NoError(t, os.Chmod(file, 0o600))
	added, err := AddNoteIncludes(t.Context(), root, []string{".kb/curation/*.md", "public/**/*.md", ".kb/curation/*.md"})
	require.NoError(t, err)
	require.Equal(t, []string{".kb/curation/*.md"}, added)
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"public/**/*.md", ".kb/curation/*.md"}, cfg.Notes.Includes, "the merged list is kept, never broadened to **/*.md")
	require.Equal(t, "wikilinks", cfg.Notes.Links)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(file)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	added, err = AddNoteIncludes(t.Context(), root, []string{".kb/curation/*.md"})
	require.NoError(t, err)
	require.Empty(t, added)
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, data, after, "a second run changes nothing")
}

func TestAddNoteIncludesStartsAnAbsentListWithTheDiscoveryDefault(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "code:\n  enabled: true\n")
	added, err := AddNoteIncludes(t.Context(), root, nil)
	require.NoError(t, err)
	require.Empty(t, added)
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Empty(t, cfg.Notes.Includes, "nothing to add leaves an absent list absent")
	added, err = AddNoteIncludes(t.Context(), root, []string{"model/rows.json"})
	require.NoError(t, err)
	require.Equal(t, []string{"model/rows.json"}, added)
	cfg, err = repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"**/*.md", "model/rows.json"}, cfg.Notes.Includes)
	for _, bad := range []string{"", "/abs/*.md", "../outside/*.md", "a/../b.md", "a\\b.md", "[unclosed"} {
		_, err := AddNoteIncludes(t.Context(), root, []string{bad})
		require.Error(t, err, bad)
	}
	_, err = AddNoteIncludes(t.Context(), t.TempDir(), []string{"model/rows.json"})
	require.ErrorIs(t, err, repoconfig.ErrNoLocalConfig, "a missing configuration is not created")
}

func TestAddNoteIncludesWaitsForAConcurrentSaveAndKeepsIt(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixtureFile(t, root, ".rhizome/config.yml", "notes:\n  includes:\n    - '**/*.md'\n")
	read, resume, saved := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		saved <- repoconfig.UpdateLocalConfig(context.Background(), root, func(cfg *repoconfig.LocalConfig) error {
			close(read)
			<-resume
			cfg.Notes.Excludes = append(cfg.Notes.Excludes, "drafts/**")
			return nil
		})
	}()
	<-read
	appended := make(chan error, 1)
	go func() {
		_, err := AddNoteIncludes(context.Background(), root, []string{"model/rows.json"})
		appended <- err
	}()
	select {
	case err := <-appended:
		close(resume)
		<-saved
		t.Fatalf("the include append passed an active configuration update: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(resume)
	require.NoError(t, <-saved)
	require.NoError(t, <-appended)
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{"**/*.md", "model/rows.json"}, cfg.Notes.Includes)
	require.Equal(t, []string{"drafts/**"}, cfg.Notes.Excludes, "the concurrent save survives")
}
