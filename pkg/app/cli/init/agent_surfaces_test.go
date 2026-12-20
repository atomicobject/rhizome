package init

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureDirExists_BasicDirectory(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	newDir := filepath.Join(tmpDir, "foo", "bar")

	err := ensureDirExists(newDir)
	require.NoError(t, err)

	info, err := os.Stat(newDir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestEnsureDirExists_AlreadyExists(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	newDir := filepath.Join(tmpDir, "existing")
	require.NoError(t, os.Mkdir(newDir, 0o755))

	err := ensureDirExists(newDir)
	require.NoError(t, err)
}

func TestEnsureDirExists_FileBlocksDirectory(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "blocker")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))

	err := ensureDirExists(filePath)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exists as a file")
}

func TestRenderAgentHarnessDocPreservesEjectedTemplateBlock(t *testing.T) {
	t.Parallel()
	existing := strings.Join([]string{
		"# Repository Guidelines",
		"",
		managedTemplateBlockStartPrefix + templateAgenticEngineering + managedTemplateBlockSuffix,
		"locally edited spec guidance",
		managedTemplateBlockEndPrefix + templateAgenticEngineering + managedTemplateBlockSuffix,
		"",
		managedTemplateBlockStartPrefix + templateProjectKB + managedTemplateBlockSuffix,
		"old project kb guidance",
		managedTemplateBlockEndPrefix + templateProjectKB + managedTemplateBlockSuffix,
		"",
	}, "\n")

	rendered := renderAgentHarnessDocWithOptions(existing, "# Repository Guidelines", []managedDocBlock{
		{key: templateProjectKB, content: "new project kb guidance"},
	}, []string{templateAgenticEngineering})

	require.Contains(t, rendered, "locally edited spec guidance")
	require.Contains(t, rendered, managedTemplateBlockStartPrefix+templateAgenticEngineering+managedTemplateBlockSuffix)
	require.Contains(t, rendered, "new project kb guidance")
	require.NotContains(t, rendered, "old project kb guidance")
}

func TestEnsureDirExists_FileBlocksParent(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "blocker")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))

	targetDir := filepath.Join(filePath, "subdir")
	err := ensureDirExists(targetDir)
	require.Error(t, err)
	// On Unix, the OS returns "not a directory" when trying to stat a path component that's a file.
	// On Windows, our code detects this earlier and returns "exists as a file".
	// Accept either error message format.
	assert.True(t, strings.Contains(err.Error(), "not a directory") || strings.Contains(err.Error(), "exists as a file"), "error should mention directory/file issue, got: %s", err.Error())
}

func TestEnsureDirExists_SymlinkToValidDirectory(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create target directory
	targetDir := filepath.Join(tmpDir, "target")
	require.NoError(t, os.Mkdir(targetDir, 0o755))

	// Create symlink to target
	linkPath := filepath.Join(tmpDir, "link")
	require.NoError(t, os.Symlink(targetDir, linkPath))

	// ensureDirExists on the symlink should succeed
	err := ensureDirExists(linkPath)
	require.NoError(t, err)
}

func TestEnsureDirExists_SymlinkToValidDirectory_CreateSubdir(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create target directory
	targetDir := filepath.Join(tmpDir, "target")
	require.NoError(t, os.Mkdir(targetDir, 0o755))

	// Create symlink to target
	linkPath := filepath.Join(tmpDir, "link")
	require.NoError(t, os.Symlink(targetDir, linkPath))

	// Creating a subdirectory inside the symlink should work
	subdir := filepath.Join(linkPath, "commands")
	err := ensureDirExists(subdir)
	require.NoError(t, err)

	// The subdir should exist inside the target
	info, err := os.Stat(filepath.Join(targetDir, "commands"))
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestEnsureDirExists_BrokenSymlink(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create symlink to non-existent target (like a container volume mount)
	linkPath := filepath.Join(tmpDir, ".claude")
	nonExistentTarget := "/workspaces/charm/volumes/.claude"
	require.NoError(t, os.Symlink(nonExistentTarget, linkPath))

	// ensureDirExists on the symlink itself should return a SkippablePathError
	err := ensureDirExists(linkPath)
	require.Error(t, err)
	assert.True(t, IsSkippablePathError(err), "expected SkippablePathError, got %T", err)
}

func TestEnsureDirExists_BrokenSymlink_CreateSubdir(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create symlink to non-existent target (like a container volume mount)
	linkPath := filepath.Join(tmpDir, ".claude")
	nonExistentTarget := "/workspaces/charm/volumes/.claude"
	require.NoError(t, os.Symlink(nonExistentTarget, linkPath))

	// Trying to create a subdirectory inside the broken symlink should return
	// a SkippablePathError (not the confusing "file exists" error)
	subdir := filepath.Join(linkPath, "commands")
	err := ensureDirExists(subdir)
	require.Error(t, err)
	assert.True(t, IsSkippablePathError(err), "expected SkippablePathError, got %T", err)
	assert.Contains(t, err.Error(), ".claude")
	// Should NOT contain the confusing "file exists" message
	assert.NotContains(t, strings.ToLower(err.Error()), "file exists")
}

func TestEnsureDirExists_SymlinkToFile(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create a file
	filePath := filepath.Join(tmpDir, "target-file")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))

	// Create symlink to the file
	linkPath := filepath.Join(tmpDir, "link")
	require.NoError(t, os.Symlink(filePath, linkPath))

	// ensureDirExists should return SkippablePathError because symlink points to a file
	err := ensureDirExists(linkPath)
	require.Error(t, err)
	assert.True(t, IsSkippablePathError(err), "expected SkippablePathError, got %T", err)
}

func TestEnsureDirExists_ParentSymlinkToFile(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create a file
	filePath := filepath.Join(tmpDir, "target-file")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))

	// Create symlink to the file
	linkPath := filepath.Join(tmpDir, "link")
	require.NoError(t, os.Symlink(filePath, linkPath))

	// Trying to create a subdir under the symlink-to-file should fail
	// On Unix, the OS returns "not a directory" when trying to lstat a path through a file.
	// On Windows, our code detects this earlier and returns "is a symlink to a non-directory".
	// Accept either error message format.
	subdir := filepath.Join(linkPath, "commands")
	err := ensureDirExists(subdir)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "not a directory") || strings.Contains(err.Error(), "symlink to a non-directory"), "error should mention directory/symlink issue, got: %s", err.Error())
}

func TestSkippablePathError_IsDetectable(t *testing.T) {
	t.Parallel()
	err := &SkippablePathError{Path: "/foo", Message: "test error"}
	assert.True(t, IsSkippablePathError(err))
	assert.False(t, IsSkippablePathError(fmt.Errorf("regular error")))
	assert.False(t, IsSkippablePathError(nil))
}

func TestApplyAgentSurfaces_CoreSkillReferencesAreInstalledDirectly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harnesses := AgentHarnesses{HasCodex: true, HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(root, harnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	refPath := filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "references", "ontology-usage.md")
	body, err := os.ReadFile(refPath)
	require.NoError(t, err)
	text := string(body)
	require.NotContains(t, text, "![[")
	require.Contains(t, text, "# Ontology usage")
	require.Contains(t, text, "ontology-query-schema")

	structuredPath := filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "references", "structured-markdown.md")
	structuredBody, err := os.ReadFile(structuredPath)
	require.NoError(t, err)
	require.NotContains(t, string(structuredBody), "![[")
	require.Contains(t, string(structuredBody), "ontology-authoring-guide")

	skillPath := filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "SKILL.md")
	skillBody, err := os.ReadFile(skillPath)
	require.NoError(t, err)
	require.Contains(t, string(skillBody), "references/ontology-usage.md")
	require.Contains(t, string(skillBody), "references/ontology-authoring.md")
	require.Contains(t, string(skillBody), "references/structured-markdown.md")
}

func TestApplyAgentSurfaces_InstallsSkillAuthoringReference(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harnesses := AgentHarnesses{HasCodex: true, HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(root, harnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	skillPath := filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "SKILL.md")
	skillBody, err := os.ReadFile(skillPath)
	require.NoError(t, err)
	text := string(skillBody)
	require.Contains(t, text, "references/skill-authoring.md")

	refPath := filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "references", "skill-authoring.md")
	refBody, err := os.ReadFile(refPath)
	require.NoError(t, err)
	refText := string(refBody)
	require.NotContains(t, refText, "![[")
	require.Contains(t, refText, "# Rhizome-enabled skill authoring")
	require.Contains(t, refText, "## Choose Rhizome mechanics")
}

func TestApplyAgentSurfaces_PlanAndImplementSkillsPreferLiveSurfaceGating(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harnesses := AgentHarnesses{HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(root, harnesses, "test", []string{templateAgenticEngineering}, AgentSurfaceOptions{})
	require.NoError(t, err)

	planBody, err := os.ReadFile(filepath.Join(root, ".agents", "skills", "agentic-engineering", "references", "plan.md"))
	require.NoError(t, err)
	planText := string(planBody)
	require.NotContains(t, planText, "rzm:skill-slot")
	require.NotContains(t, planText, "rzm agent start")

	implementBody, err := os.ReadFile(filepath.Join(root, ".agents", "skills", "agentic-engineering", "references", "implement.md"))
	require.NoError(t, err)
	implementText := string(implementBody)
	require.NotContains(t, implementText, "rzm:skill-slot")
	require.Contains(t, implementText, "traceability section of `references/specify.md`")
	traceabilityBody, err := os.ReadFile(filepath.Join(root, ".agents", "skills", "agentic-engineering", "references", "specify.md"))
	require.NoError(t, err)
	require.Contains(t, string(traceabilityBody), "## Traceability links")
	require.Contains(t, string(traceabilityBody), "rzm agent node-link --target")
	require.Contains(t, string(traceabilityBody), "locator.wikilink")
	for _, retired := range []string{"specify", "effort-new", "plan", "implement", "effort-finish"} {
		require.NoDirExists(t, filepath.Join(root, ".agents", "skills", retired))
	}
}

func TestApplyAgentSurfaces_CoreSkillRoutesStructuredMarkdownAndOntologyAuthoringSeparately(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harnesses := AgentHarnesses{HasCodex: true, HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(root, harnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	skillPath := filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "SKILL.md")
	skillBody, err := os.ReadFile(skillPath)
	require.NoError(t, err)
	text := string(skillBody)
	require.Contains(t, text, "references/structured-markdown.md")
	require.Contains(t, text, "references/ontology-authoring.md")
	require.Contains(t, text, "references/views.md")

	structuredBody, err := os.ReadFile(filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "references", "structured-markdown.md"))
	require.NoError(t, err)
	require.Contains(t, string(structuredBody), "ontology-inspect")
	require.Contains(t, string(structuredBody), "ontology-authoring-guide")

	ontologyBody, err := os.ReadFile(filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "references", "ontology-authoring.md"))
	require.NoError(t, err)
	require.Contains(t, string(ontologyBody), "high-risk route")
	require.Contains(t, string(ontologyBody), "content migration")
}

func TestApplyAgentSurfaces_CoreSkillDocumentsIndexedRichStartSemantics(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harnesses := AgentHarnesses{HasCodex: true, HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(root, harnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	sessionBody, err := os.ReadFile(filepath.Join(root, ".agents", "skills", coreRhizomeSkillName, "references", "sessions.md"))
	require.NoError(t, err)
	sessionText := string(sessionBody)
	require.Contains(t, sessionText, "rzm index")
}

func TestApplyAgentSurfaces_SkillDescriptionsCoverOntologyDrivenWorkflows(t *testing.T) {
	t.Parallel()
	markdownRoot := t.TempDir()
	markdownHarnesses := AgentHarnesses{HasCodex: true, HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(markdownRoot, markdownHarnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	onboardBody, err := os.ReadFile(filepath.Join(markdownRoot, ".agents", "skills", coreRhizomeSkillName, "references", "onboarding.md"))
	require.NoError(t, err)
	onboardText := string(onboardBody)
	require.Contains(t, onboardText, "read-only orientation")
	require.Contains(t, onboardText, "query-recipe list")
	require.Contains(t, onboardText, "rzm index")

	starterRoot := t.TempDir()
	starterHarnesses := AgentHarnesses{HasClaude: true}

	_, err = applyAgentSurfacesForTest(starterRoot, starterHarnesses, "test", []string{templateAgenticEngineering}, AgentSurfaceOptions{})
	require.NoError(t, err)

	routerBody, err := os.ReadFile(filepath.Join(starterRoot, ".claude", "skills", "agentic-engineering", "SKILL.md"))
	require.NoError(t, err)
	routerText := string(routerBody)
	require.Contains(t, routerText, "| Route | When | Load |")
	require.Contains(t, routerText, "references/specify.md")
	require.Contains(t, routerText, "references/implement.md")
	require.Contains(t, routerText, "references/close.md")
	require.NoFileExists(t, filepath.Join(starterRoot, ".claude", "skills", "code-docs", "SKILL.md"))
	require.NoFileExists(t, filepath.Join(starterRoot, ".claude", "skills", "development-loop", "SKILL.md"))

	ingestBody, err := os.ReadFile(filepath.Join(starterRoot, ".claude", "skills", "agentic-engineering", "references", "ingest-transcript.md"))
	require.NoError(t, err)
	ingestText := string(ingestBody)
	require.Contains(t, ingestText, "agentic-engineering specify")
}

func TestApplyAgentSurfaces_CoreSkillExplainsDocumentationBindings(t *testing.T) {
	t.Parallel()
	markdownRoot := t.TempDir()
	markdownHarnesses := AgentHarnesses{HasCodex: true, HasAgentSkills: true}

	_, err := applyAgentSurfacesForTest(markdownRoot, markdownHarnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	require.NoFileExists(t, filepath.Join(markdownRoot, ".agents", "skills", "rhizome-hub-notes", "SKILL.md"))

	docBindingBody, err := os.ReadFile(filepath.Join(markdownRoot, ".agents", "skills", coreRhizomeSkillName, "references", "documentation-bindings.md"))
	require.NoError(t, err)
	docBindingText := string(docBindingBody)
	require.Contains(t, docBindingText, "coderefs")
	require.Contains(t, docBindingText, "code anchors")
	require.Contains(t, docBindingText, "typed relations")
	require.Contains(t, docBindingText, "companion docs")

}

func TestApplyAgentSurfaces_SkipsAllFilesWhenAgentsDisabled(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	updated, err := applyAgentSurfacesForTest(root, AgentHarnesses{}, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)
	require.Empty(t, updated)
	require.NoFileExists(t, filepath.Join(root, "RHIZOME.md"))
	require.NoFileExists(t, filepath.Join(root, "AGENTS.md"))
}

func TestApplyAgentSurfaces_KeepsOpenAgentAndClaudeSkillsInSync(t *testing.T) {
	t.Parallel()
	base, err := loadSkillTemplates()
	require.NoError(t, err)
	require.NotEmpty(t, base)
	var rhizomeSkills []string
	for _, skill := range base {
		if strings.HasPrefix(skill.Name, "rhizome") {
			rhizomeSkills = append(rhizomeSkills, skill.Name)
		}
	}
	require.Equal(t, []string{coreRhizomeSkillName}, rhizomeSkills)
	bundled, err := loadStarterSkillTemplates(templateAgenticEngineering)
	require.NoError(t, err)
	require.NotEmpty(t, bundled)

	for _, tc := range []struct {
		name      string
		harnesses AgentHarnesses
		targets   []string
		starters  []string
	}{
		{"shared core", AgentHarnesses{HasAgentSkills: true}, []string{".agents"}, nil},
		{"claude core", AgentHarnesses{HasClaude: true}, []string{".claude"}, nil},
		{"both core", AgentHarnesses{HasAgentSkills: true, HasClaude: true}, []string{".agents", ".claude"}, nil},
		{"shared starter", AgentHarnesses{HasAgentSkills: true}, []string{".agents"}, []string{templateAgenticEngineering}},
		{"claude starter", AgentHarnesses{HasClaude: true}, []string{".claude"}, []string{templateAgenticEngineering}},
		{"both starter", AgentHarnesses{HasAgentSkills: true, HasClaude: true}, []string{".agents", ".claude"}, []string{templateAgenticEngineering}},
		{"both complex domain", AgentHarnesses{HasAgentSkills: true, HasClaude: true}, []string{".agents", ".claude"}, []string{templateAgenticEngineering, templateComplexDomain, templateActionItems}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			_, err := applyAgentSurfacesForTest(root, tc.harnesses, "test", tc.starters, AgentSurfaceOptions{})
			require.NoError(t, err)
			skills, err := loadAllSkillTemplates(tc.starters)
			require.NoError(t, err)
			require.NotEmpty(t, skills)
			for _, target := range tc.targets {
				skillRoot := filepath.Join(root, target, "skills")
				for _, skill := range skills {
					for _, file := range skill.Files {
						path := filepath.Join(skillRoot, skill.Name, filepath.FromSlash(file.Path))
						body, err := os.ReadFile(path)
						require.NoError(t, err)
						require.NotContains(t, string(body), "rzm:skill-slot")
						if len(tc.targets) == 2 {
							other := filepath.Join(root, tc.targets[0], "skills", skill.Name, filepath.FromSlash(file.Path))
							otherBody, err := os.ReadFile(other)
							require.NoError(t, err)
							require.Equal(t, otherBody, body)
						}
					}
					matches, err := skillTemplateMatchesOnDisk(skillRoot, skills, skill.Name)
					require.NoError(t, err)
					require.True(t, matches, "%s/%s differs from canonical source", target, skill.Name)
				}
				for _, retired := range retiredCoreSkillNames {
					require.NoDirExists(t, filepath.Join(skillRoot, retired))
				}
				if len(tc.starters) == 0 {
					for _, skill := range bundled {
						require.NoFileExists(t, filepath.Join(skillRoot, skill.Name, "SKILL.md"))
					}
					require.FileExists(t, filepath.Join(skillRoot, coreRhizomeSkillName, "references", "sessions.md"))
					require.FileExists(t, filepath.Join(skillRoot, coreRhizomeSkillName, "references", "structured-markdown.md"))
				}
			}
			if len(tc.starters) > 1 {
				specify, err := os.ReadFile(filepath.Join(root, ".agents", "skills", "agentic-engineering", "references", "specify.md"))
				require.NoError(t, err)
				require.Contains(t, string(specify), "domain-topic-survey")
			}
		})
	}
}

func TestApplyAgentSurfaces_CommandCountMatchesTemplates(t *testing.T) {
	t.Parallel()
	// Load command templates to get expected count. It is valid for a bundle to
	// expose skills directly without slash-command wrappers.
	templates, err := loadCommandTemplates()
	require.NoError(t, err)
	expectedCount := len(templates)

	root := t.TempDir()
	harnesses := AgentHarnesses{HasClaude: true, HasCursor: true, HasCodex: true, HasAgentSkills: true}

	_, err = applyAgentSurfacesForTest(root, harnesses, "test", nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	// Check each agent surface has the expected number of commands
	surfaces := []struct {
		name string
		dir  string
	}{
		{"claude commands", filepath.Join(root, ".claude", "commands")},
		{"claude prompts", filepath.Join(root, ".claude", "prompts")},
		{"cursor commands", filepath.Join(root, ".cursor", "commands")},
		{"codex commands", filepath.Join(root, ".codex", "commands")},
		{"codex prompts", filepath.Join(root, ".codex", "prompts")},
	}

	for _, surface := range surfaces {
		entries, err := os.ReadDir(surface.dir)
		if os.IsNotExist(err) {
			assert.Zero(t, expectedCount, "%s should exist when commands ship", surface.name)
			continue
		}
		require.NoError(t, err, "failed to read %s", surface.name)
		assert.Equal(t, expectedCount, len(entries), "%s should have %d commands (one per template)", surface.name, expectedCount)
	}
}

func TestApplyAgentSurfaces_UsesCLIWorkflowsInGeneratedDocs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harnesses := AgentHarnesses{HasAgents: true, HasClaude: true, HasCursor: true, HasCodex: true, HasAgentSkills: true}
	cfg := repoconfig.LocalConfig{Code: repoconfig.LocalCodeConfig{Enabled: true}}

	section, err := renderRhizomeMd(cfg)
	require.NoError(t, err)

	_, err = applyAgentSurfacesForTest(root, harnesses, section, nil, AgentSurfaceOptions{})
	require.NoError(t, err)

	disallowed := []string{
		"rhizome:",
		"mcp__rhizome__",
		"vault + MCP",
		"MCP server",
		"When to use MCP tools",
	}

	assertNoLegacyMarkers := func(path string) {
		t.Helper()
		body, err := os.ReadFile(path)
		require.NoError(t, err)
		text := string(body)
		for _, marker := range disallowed {
			require.NotContains(t, text, marker, "unexpected legacy marker %q in %s", marker, path)
		}
	}

	agentsPath := filepath.Join(root, "AGENTS.md")
	assertNoLegacyMarkers(agentsPath)
	agentsBody, err := os.ReadFile(agentsPath)
	require.NoError(t, err)
	require.Contains(t, string(agentsBody), managedRhizomeBlockStart)
	require.Contains(t, string(agentsBody), "# Rhizome integration")
	for _, retired := range retiredCoreSkillNames {
		require.NotContains(t, string(agentsBody), retired)
	}

	claudePath := filepath.Join(root, "CLAUDE.md")
	assertNoLegacyMarkers(claudePath)

	skillRoots := []string{
		filepath.Join(root, ".claude", "skills"),
		filepath.Join(root, ".agents", "skills"),
	}

	skillTemplates, err := loadSkillTemplates()
	require.NoError(t, err)
	for _, skillRoot := range skillRoots {
		for _, tmpl := range skillTemplates {
			skillPath := filepath.Join(skillRoot, tmpl.Name, "SKILL.md")
			assertNoLegacyMarkers(skillPath)
			body, err := os.ReadFile(skillPath)
			require.NoError(t, err)
			require.Contains(t, string(body), "rzm agent", "expected CLI guidance in %s", skillPath)
		}
	}
}

func TestRenderAgentHarnessDocKeepsCoreBlockPositionWhenTemplateBlocksArePreserved(t *testing.T) {
	t.Parallel()
	existing := strings.Join([]string{
		"# Repo",
		"",
		buildManagedRhizomeBlock("old core"),
		"",
		buildManagedTemplateBlock("core", "core guidance"),
		"",
		buildManagedTemplateBlock(templateAgenticEngineering, "kept local guidance"),
		"",
	}, "\n")

	rendered := renderAgentHarnessDocWithOptions(existing, "# Repo", []managedDocBlock{
		{key: "rhizome", content: "new core"},
		{key: "core", content: "core guidance"},
	}, []string{templateAgenticEngineering})

	coreAt := strings.Index(rendered, managedRhizomeBlockStart)
	templateAt := strings.Index(rendered, managedTemplateBlockStartPrefix+"core"+managedTemplateBlockSuffix)
	preservedAt := strings.Index(rendered, managedTemplateBlockStartPrefix+templateAgenticEngineering+managedTemplateBlockSuffix)
	require.Contains(t, rendered, "new core")
	require.NotContains(t, rendered, "old core")
	require.Contains(t, rendered, "kept local guidance")
	require.Equal(t, 1, strings.Count(rendered, managedRhizomeBlockStart))
	require.Less(t, coreAt, templateAt)
	require.Less(t, coreAt, preservedAt)
}

// A marker counts as a fence only on its own line, and a BEGIN with no END
// stops init before it writes anything instead of dropping the text after it.
func TestManagedFencesNeverTruncateUserProse(t *testing.T) {
	t.Parallel()
	begin := managedTemplateBlockStartPrefix + templateActionItems + managedTemplateBlockSuffix
	cases := []struct {
		name, existing, wantErr string
	}{
		{
			name:     "missing END",
			existing: "# Mine\n\n" + begin + "\nbody\n\n## My own notes\nkeep me\n",
			wantErr:  `malformed managed block in AGENTS.md: "` + begin + `" on line 3 has no matching "<!-- END RZM INIT TEMPLATE BLOCK: action-items -->" line`,
		},
		{
			name:     "missing core END",
			existing: "# Mine\n\n" + managedRhizomeBlockStart + "\nold\n\n## My own notes\nkeep me\n",
			wantErr:  `malformed managed block in AGENTS.md: "` + managedRhizomeBlockStart + `" on line 3`,
		},
		{
			name:     "marker quoted mid-line",
			existing: "# Mine\n\nWe use `" + begin + "` fences.\n\n## More prose\nkeep me\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root, "AGENTS.md", tc.existing)

			_, err := syncGeneratedFiles(root, generatedInputs{
				harnesses: AgentHarnesses{HasAgents: true, HasAgentSkills: true},
				section:   "test guidance",
				templates: []string{templateCore, templateActionItems},
			}, failUI{t})

			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Equal(t, tc.existing, readTestFile(t, root, "AGENTS.md"))
				require.NoFileExists(t, filepath.Join(root, ".agents", "skills", "rhizome", "SKILL.md"), "no other planned file is written")
				return
			}
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(readTestFile(t, root, "AGENTS.md"), strings.TrimSpace(tc.existing)+"\n\n"), "the user's prose survives")
		})
	}
}

func TestRenderRepoConfigCompact(t *testing.T) {
	t.Parallel()
	defaultCfg := repoconfig.LocalConfig{
		Code: repoconfig.LocalCodeConfig{
			Enabled:           true,
			DisabledLanguages: []string{"python", "cs"},
		},
	}
	got := renderRepoConfig(defaultCfg)
	require.Equal(t, "- Config: `.rhizome/config.yml`, ignore: `.rhizome/ignore`. Notes: Markdown/HTML. Code: whole repository (anchors enabled; disabled anchors: `python`, `cs`).", got)
	require.NotContains(t, got, "\n")

	customCfg := repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{
			Includes: []string{"docs/**/*.md", ".kb/curation/_conflicts.md"},
			Links:    "wikilinks",
		},
		FileCtx: repoconfig.LocalFileContextConfig{
			DocPatterns: []string{"README.md", "CONTEXT.md"},
		},
		Code: repoconfig.LocalCodeConfig{
			Go: &repoconfig.LocalCodeLangConfig{Roots: []string{"cmd", "pkg"}},
		},
	}
	custom := renderRepoConfig(customCfg)
	require.Contains(t, custom, "Notes: `docs/**/*.md`, `.kb/curation/_conflicts.md` (links: `wikilinks`)")
	require.Contains(t, custom, "Code: limited to `cmd`, `pkg` (anchors enabled)")
	require.Contains(t, custom, "- Module docs (`file_context`): `README.md`, `CONTEXT.md`.")
}
