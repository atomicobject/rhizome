package init

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

var graphQLFence = regexp.MustCompile("(?s)```graphql\n(.*?)```")

// Agents copy the ao-kb-rhizome skill's GraphQL, so every fenced block must
// validate against the starter's static SDL plus a generated model schema.
func TestAOKBRhizomeSkillGraphQLValidates(t *testing.T) {
	t.Parallel()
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
