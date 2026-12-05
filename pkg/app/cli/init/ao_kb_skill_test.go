package init

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

var (
	graphQLFence    = regexp.MustCompile("(?s)```graphql\n(.*?)```")
	graphQLSDLFence = regexp.MustCompile("(?s)```graphql-sdl\n(.*?)```")
)

// Agents copy the ao-kb-rhizome skill's GraphQL, so every fenced block must
// validate against the starter's static SDL plus a generated model schema.
func TestAOKBRhizomeSkillGraphQLValidates(t *testing.T) {
	root := installAOKBFixture(t)
	model, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "testdata", "ao-kb", "expected-model.graphql"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "modules", "ao-kb", "ontology", "ao-model.generated.graphql"), model, 0o644))

	vault := obsidian.VaultDefinition{Name: "booking", Root: root, Includes: []string{"**/*.md"}, Links: obsidian.LinkTypeBoth}
	runtime, cleanup, err := ontologytest.Open(context.Background(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{})
	require.NoError(t, err)
	defer cleanup()
	exec, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)

	skill := filepath.Join("templates", "starters", "ao-kb", "agents", "skills", "ao-kb-rhizome")
	files, err := filepath.Glob(filepath.Join(skill, "references", "*.md"))
	require.NoError(t, err)
	blocks := 0
	for _, file := range append(files, filepath.Join(skill, "SKILL.md")) {
		body, err := os.ReadFile(file)
		require.NoError(t, err)
		for _, match := range graphQLFence.FindAllStringSubmatch(normalizeTemplateNewlines(string(body)), -1) {
			blocks++
			_, errs := ontologyquery.Prepare(exec, match[1])
			require.Emptyf(t, errs, "%s:\n%s", file, match[1])
		}
	}
	require.NotZero(t, blocks, "the skill should ship GraphQL examples")
}

// Every fenced ```graphql query in the primary ao-kb skill must compile against
// BOTH the static native-only schema (no ao-model.generated.graphql) AND the
// model-enabled toolkit schema.
func TestAOKBSkillGraphQLValidates(t *testing.T) {
	skill := filepath.Join("templates", "starters", "ao-kb", "agents", "skills", "ao-kb")
	files, err := filepath.Glob(filepath.Join(skill, "references", "*.md"))
	require.NoError(t, err)
	require.Len(t, files, 10, "expected all 10 ao-kb skill reference files")
	allFiles := append(files, filepath.Join(skill, "SKILL.md"))

	modes := []struct {
		name         string
		includeModel bool
	}{
		{name: "static-native", includeModel: false},
		{name: "model-enabled", includeModel: true},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			root := installAOKBFixture(t)
			if mode.includeModel {
				model, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "testdata", "ao-kb", "expected-model.graphql"))
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "modules", "ao-kb", "ontology", "ao-model.generated.graphql"), model, 0o644))
			}

			vault := obsidian.VaultDefinition{
				Name:     "ao-kb-skill-" + mode.name,
				Root:     root,
				Includes: []string{"**/*.md", "model/**/*.yaml"},
				Links:    obsidian.LinkTypeBoth,
			}
			runtime, cleanup, err := ontologytest.Open(context.Background(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{})
			require.NoError(t, err)
			defer cleanup()
			exec, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
			require.NoError(t, err)

			blocks := 0
			for _, file := range allFiles {
				body, err := os.ReadFile(file)
				require.NoError(t, err)
				for _, match := range graphQLFence.FindAllStringSubmatch(normalizeTemplateNewlines(string(body)), -1) {
					blocks++
					_, errs := ontologyquery.Prepare(exec, match[1])
					require.Emptyf(t, errs, "%s (%s):\n%s", file, mode.name, match[1])
				}
			}
			require.NotZero(t, blocks, "the ao-kb skill should ship validated GraphQL examples")
		})
	}
}

// Every fenced ```graphql-sdl block in the ao-kb skill (such as Tier 2 project
// extensions in extend.md) must load cleanly as .rhizome/ontology/project.graphql
// and build an executable schema without collisions or errors.
func TestAOKBSkillSDLValidates(t *testing.T) {
	skill := filepath.Join("templates", "starters", "ao-kb", "agents", "skills", "ao-kb")
	files, err := filepath.Glob(filepath.Join(skill, "references", "*.md"))
	require.NoError(t, err)
	allFiles := append(files, filepath.Join(skill, "SKILL.md"))

	sdlBlocks := 0
	for _, file := range allFiles {
		body, err := os.ReadFile(file)
		require.NoError(t, err)
		for _, match := range graphQLSDLFence.FindAllStringSubmatch(normalizeTemplateNewlines(string(body)), -1) {
			sdlBlocks++
			root := installAOKBFixture(t)
			projectSDLPath := filepath.Join(root, ".rhizome", "ontology", "project.graphql")
			require.NoError(t, os.MkdirAll(filepath.Dir(projectSDLPath), 0o755))
			require.NoError(t, os.WriteFile(projectSDLPath, []byte(match[1]), 0o644))

			compiled, err := schema.LoadSchema(root)
			require.NoErrorf(t, err, "%s SDL failed schema.LoadSchema:\n%s", file, match[1])
			_, err = ontologyquery.BuildExecutableSchema(compiled)
			require.NoErrorf(t, err, "%s SDL failed BuildExecutableSchema:\n%s", file, match[1])
		}
	}
	require.NotZero(t, sdlBlocks, "the ao-kb skill should ship at least one validated graphql-sdl extension example")
}

// Keep the starter's managed AGENTS.md snippet compact (<= 8 non-empty lines).
func TestAOKBSkillAgentsMDBudget(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("templates", "starters", "ao-kb", "agents", "AGENTS.md"))
	require.NoError(t, err)
	nonEmpty := 0
	for _, line := range strings.Split(normalizeTemplateNewlines(string(raw)), "\n") {
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
	}
	require.LessOrEqual(t, nonEmpty, 8, "ao-kb AGENTS.md should stay <= 8 non-empty lines, got %d", nonEmpty)
	require.Contains(t, string(raw), "`ao-kb`")
	require.Contains(t, string(raw), "`ao-kb-setup`")
	require.Contains(t, string(raw), "`ao-kb-rhizome`")
}
