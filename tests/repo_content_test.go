//go:build repo_content

package repocontent_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	cliinit "github.com/atomicobject/rhizome/pkg/app/cli/init"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/queryrecipe"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

var retiredCoreSkills = []string{"rhizome-note-authoring", "rhizome-onboard", "rhizome-ontology", "rhizome-skill-creator"}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(root, "go.mod"))
	return root
}

func TestManagedRhizomeRouterStructure(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repositoryRoot(t), "docs", "rhizome-md-templates", "RHIZOME.md"))
	require.NoError(t, err)
	text := string(body)
	for _, heading := range []string{"# Rhizome integration", "## Route through the Rhizome skill", "## Integration failures", "### Repo configuration"} {
		require.Contains(t, text, heading)
	}
	require.Contains(t, text, "{{REPO_CONFIG}}")
	require.Contains(t, text, "proceed with ordinary coding work")
	require.LessOrEqual(t, len(strings.Split(text, "\n")), 25)
	require.LessOrEqual(t, len(text), 1200, "core managed RHIZOME.md block must stay lean on always-on root context")
	for _, forbidden := range append(retiredCoreSkills, "rzm agent start --profile") {
		require.NotContains(t, text, forbidden)
	}
}

func TestRepositoryGeneratedAgentGuidanceIsCurrent(t *testing.T) {
	root := repositoryRoot(t)
	plan, err := cliinit.Plan(cliinit.RunOptions{
		Env: testkit.Env(t),
		Dir: root,
	})
	require.NoError(t, err)
	require.True(t, plan.Configured)
	pending := append([]string{}, plan.Writes.Files...)
	for _, decision := range plan.Writes.Decisions {
		pending = append(pending, decision.Path)
		pending = append(pending, decision.Copies...)
	}
	for _, path := range pending {
		file, _, _ := strings.Cut(filepath.ToSlash(path), "#")
		if file == "AGENTS.md" || file == "CLAUDE.md" || generatedGuidanceFile(file) {
			t.Errorf("%s: edit the template and refresh generated agent guidance with rzm init", path)
		}
	}
	var record struct {
		Written map[string]string `yaml:"written"`
	}
	body, err := os.ReadFile(filepath.Join(root, ".rhizome", "generated-files.yml"))
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(body, &record))
	for file, fingerprint := range record.Written {
		if !generatedGuidanceFile(file) {
			continue
		}
		path := filepath.FromSlash(file)
		require.True(t, filepath.IsLocal(path) && filepath.Clean(path) == path, file)
		content, err := os.ReadFile(filepath.Join(root, path))
		require.NoError(t, err, file)
		content = bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
		sum := sha256.Sum256(append(bytes.TrimRight(content, "\n"), '\n'))
		if hex.EncodeToString(sum[:8]) != fingerprint {
			t.Errorf("%s: edit the template and refresh generated agent guidance with rzm init", file)
		}
	}
}

func generatedGuidanceFile(file string) bool {
	return strings.HasPrefix(file, ".agents/skills/") ||
		strings.HasPrefix(file, ".claude/skills/") ||
		strings.HasPrefix(file, ".cursor/rules/")
}

func TestLiveAgentSkillsExcludeRetiredRoutes(t *testing.T) {
	root := repositoryRoot(t)
	checked := 0
	for _, harness := range []string{".agents", ".claude"} {
		skillRoot := filepath.Join(root, harness, "skills")
		require.DirExists(t, skillRoot)
		err := filepath.WalkDir(skillRoot, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || strings.HasPrefix(entry.Name(), ".env") {
				return nil
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			checked++
			for _, retired := range retiredCoreSkills {
				require.NotContains(t, string(body), retired, path)
			}
			return nil
		})
		require.NoError(t, err)
	}
	require.Positive(t, checked)
}

func TestDefaultRepoRecipesValidateAgainstRepoSchema(t *testing.T) {
	root := repositoryRoot(t)
	recipes, issues := queryrecipe.LoadDefaultSources(root)
	require.Empty(t, issues)
	require.NotEmpty(t, recipes)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	executable, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	require.Empty(t, queryrecipe.Validate(recipes, executable).Issues)
}

func TestCoreStarterOwnsSharedRuntimeRecipes(t *testing.T) {
	root := filepath.Join(repositoryRoot(t), "pkg", "app", "cli", "init", "templates", "starters")
	ids := func(starter, name string) map[string]bool {
		recipes, issues := queryrecipe.LoadPath(filepath.Join(root, starter, "module", "recipes", name))
		require.Empty(t, issues)
		result := map[string]bool{}
		for _, recipe := range recipes {
			result[recipe.ID] = true
		}
		return result
	}
	core := ids("core", "core.yaml")
	actionItems := ids("action-items", "action-items.yaml")
	legacyAssessment := ids("legacy-assessment", "legacy-assessment.yaml")
	engineering := ids("agentic-engineering", "spec-driven.yaml")
	for _, id := range []string{"runtime-authoring-context", "runtime-schema-capability-pack"} {
		require.Contains(t, core, id)
		require.NotContains(t, engineering, id)
	}
	require.NotContains(t, core, "assessment-assumptions")
	require.NotContains(t, actionItems, "assessment-assumptions")
	require.Contains(t, legacyAssessment, "assessment-assumptions")
}

func TestShippedEngineeringRecipesValidateAgainstStarterSchema(t *testing.T) {
	root := repositoryRoot(t)
	recipes, issues := queryrecipe.LoadPath(filepath.Join(root, "pkg", "app", "cli", "init", "templates", "starters", "agentic-engineering", "module", "recipes"))
	require.Empty(t, issues)
	require.NotEmpty(t, recipes)
	installed := t.TempDir()
	require.NoError(t, cliinit.Run(cliinit.RunOptions{Env: testkit.Env(t), Dir: installed, Workflow: "agentic-engineering", BinaryManager: "external", Stdout: io.Discard, Stderr: io.Discard}))
	schema, err := ontoschema.LoadSchema(installed)
	require.NoError(t, err)
	executable, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	require.Empty(t, queryrecipe.Validate(recipes, executable).Issues)
}
