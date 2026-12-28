package init

import (
	"bytes"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/skilloverlay"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/stretchr/testify/require"
)

func TestExpandAgentTemplateEmbeds_ExpandsOutsideCode(t *testing.T) {
	t.Parallel()
	in := "before\n![[Ontology overview]]\nafter\n"
	out, err := expandAgentTemplateEmbeds(in)
	require.NoError(t, err)
	require.NotContains(t, out, "![[Ontology overview]]")
	require.Contains(t, out, "## Ontology overview")
}

func TestExpandAgentTemplateEmbeds_IgnoresInlineCodeSpans(t *testing.T) {
	t.Parallel()
	in := "`![[Ontology overview]]`"
	out, err := expandAgentTemplateEmbeds(in)
	require.NoError(t, err)
	require.Equal(t, in, out)
}

func TestExpandAgentTemplateEmbeds_IgnoresFencedCodeBlocks(t *testing.T) {
	t.Parallel()
	in := strings.Join([]string{
		"```text",
		"![[Ontology overview]]",
		"```",
		"",
	}, "\n")
	out, err := expandAgentTemplateEmbeds(in)
	require.NoError(t, err)
	require.Equal(t, in, out)
}

func TestExpandAgentTemplateEmbeds_ExpandsAfterFences(t *testing.T) {
	t.Parallel()
	in := strings.Join([]string{
		"before",
		"```md",
		"![[Ontology overview]]",
		"```",
		"after",
		"![[Ontology overview]]",
		"",
	}, "\n")
	out, err := expandAgentTemplateEmbeds(in)
	require.NoError(t, err)

	require.Contains(t, out, "## Ontology overview")
	require.Equal(t, 1, strings.Count(out, "![[Ontology overview]]"))
}

func TestAgenticEngineeringSkillTopology(t *testing.T) {
	t.Parallel()
	skills, err := loadStarterSkillTemplates(templateAgenticEngineering)
	require.NoError(t, err)

	actual := make([]string, 0, len(skills))
	for _, skill := range skills {
		actual = append(actual, skill.Name)
	}
	sort.Strings(actual)
	require.Equal(t, []string{"agentic-engineering"}, actual)

	router := requireSkillTemplate(t, skills, "agentic-engineering")
	body := string(requireSkillTemplateFile(t, router, "SKILL.md").Content)
	referenceLines := 0
	for _, ref := range []string{
		"status.md", "specify.md", "explore.md", "effort.md", "plan.md",
		"implement.md", "review.md", "close.md", "settle.md", "decide.md",
		"foundation-review.md", "ingest-transcript.md",
	} {
		require.Contains(t, body, "references/"+ref)
		content := requireSkillTemplateFile(t, router, "references/"+ref).Content
		require.NotEmpty(t, content)
		referenceLines += len(strings.Split(string(content), "\n"))
	}
	planning := requireSkillTemplateFile(t, router, "references/plan.md")
	require.Contains(t, string(planning.Content), "references/batch-plan-template.md")
	batchTemplate := requireSkillTemplateFile(t, router, "references/batch-plan-template.md")
	require.NotEmpty(t, batchTemplate.Content)
	require.LessOrEqual(t, len(strings.Split(body, "\n")), 90, "router should remain a compact dispatcher")
	require.LessOrEqual(t, referenceLines, 280, "one short reference per route, overlay slots included")
	require.Contains(t, string(requireSkillTemplateFile(t, router, "references/review.md").Content), "references/scored-rounds.md")
	for _, alias := range []string{"`classify`", "`gates`", "`align`", "`reconcile`", "`compound`", "`finish`"} {
		require.Contains(t, body, alias, "earlier phase arguments must still route")
	}
	for _, universal := range []string{"rzm agent start", "semantic-query", "file-context", "note move"} {
		require.NotContains(t, body, universal)
	}
}

func TestAgenticEngineeringEffortIdentifiersUseDatetimeContract(t *testing.T) {
	t.Parallel()
	files, err := loadStarterOntologyTemplates(templateAgenticEngineering)
	require.NoError(t, err)
	require.Len(t, files, 1)
	schema := string(files[0].Content)
	require.Contains(t, schema, `@identifier(strategy: DATETIME, preferred: true, prefix: "EFF")`)
	require.NotContains(t, schema, `@identifier(strategy: SEQUENTIAL, preferred: true, prefix: "EFF")`)

	guide, err := os.ReadFile(filepath.Join("templates", "starters", templateAgenticEngineering, "repo", "docs", "reference", "guides", "spec-driven-query-bundle.md"))
	require.NoError(t, err)
	require.Contains(t, string(guide), "next-id --type EffortNote --path")
}

func TestAgenticEngineeringPhaseResourcesWireWorkflowLeverage(t *testing.T) {
	t.Parallel()
	skills, err := loadStarterSkillTemplates(templateAgenticEngineering)
	require.NoError(t, err)
	router := requireSkillTemplate(t, skills, "agentic-engineering")

	var bundle strings.Builder
	for _, file := range router.Files {
		bundle.Write(file.Content)
		bundle.WriteByte('\n')
	}
	body := bundle.String()
	for _, id := range []string{
		"effort-execution-context",
		"frozen-spec-index-pack",
		"frozen-spec-detail-pack",
		"story-acceptance-pack",
		"closure-drift-pack",
		"runtime-code-evidence-pack",
		"runtime-note-code-evidence-pack",
		"topic-typed-survey",
	} {
		require.Containsf(t, body, "--id "+id, "router resources orphan workflow recipe %s", id)
	}
	require.Contains(t, body, "validate frozen-scope-drift")
}

func TestAgenticEngineeringPhasesConsultConcernDocsContextually(t *testing.T) {
	t.Parallel()
	router := requireSkillTemplate(t, mustLoadStarterSkills(t), "agentic-engineering")
	reads := map[string][]string{
		"status.md":    {"docs/engineering/README.md", "docs/engineering/review-and-approval.md"},
		"specify.md":   {"docs/engineering/documentation.md", "docs/engineering/review-and-approval.md"},
		"plan.md":      {"docs/engineering/architecture.md", "docs/engineering/testing-policy.md", "docs/engineering/documentation.md", "docs/engineering/release.md"},
		"implement.md": {"docs/engineering/testing-policy.md", "docs/engineering/quality-gates.md", "docs/engineering/architecture.md", "docs/engineering/documentation.md", "docs/engineering/release.md"},
		"review.md":    {"docs/engineering/review-and-approval.md"},
		"close.md":     {"docs/engineering/quality-gates.md", "docs/engineering/release.md", "docs/engineering/review-and-approval.md", "docs/engineering/testing-policy.md", "docs/engineering/documentation.md"},
		"settle.md":    {"docs/engineering/release.md"},
	}
	for ref, docs := range reads {
		body := string(requireSkillTemplateFile(t, router, "references/"+ref).Content)
		for _, doc := range docs {
			require.Containsf(t, body, doc, "%s should consult %s", ref, doc)
		}
		require.NotContainsf(t, body, "docs/engineering/workflow.md", "%s references a retired phase doc", ref)
		require.NotContainsf(t, body, "docs/engineering/efforts.md", "%s references a retired phase doc", ref)
		require.NotContainsf(t, body, "## Stop", "%s should describe decision boundaries, not stops", ref)
	}
}

func TestAgenticEngineeringWorkflowSkillsAreThinAndClosed(t *testing.T) {
	t.Parallel()
	router := requireSkillTemplate(t, mustLoadStarterSkills(t), "agentic-engineering")
	for _, name := range []string{"foundation-review", "ingest-transcript"} {
		body := string(requireSkillTemplateFile(t, router, "references/"+name+".md").Content)
		require.LessOrEqualf(t, len(strings.Split(body, "\n")), 58, "workflow route %s should remain small", name)
		for _, section := range []string{"## Deliverable", "## Authority", "## Decision boundaries"} {
			require.Containsf(t, body, section, "workflow route %s lacks %s", name, section)
		}
		require.NotContainsf(t, body, "## Stop", "workflow route %s should describe decision boundaries", name)
		require.NotContainsf(t, body, "../agentic-engineering", "workflow route %s may not address a sibling bundle", name)
	}

	requireSkillTemplateFile(t, router, "references/spec-template.md")
	require.Contains(t, string(requireSkillTemplateFile(t, router, "references/specify.md").Content), "## Traceability links")
	ingest := string(requireSkillTemplateFile(t, router, "references/ingest-transcript.md").Content)
	require.Contains(t, ingest, "docs/reference/guides/ontology-driven-transcript-ingestion.md")
}

func TestAgenticEngineeringClosureIsLazyAndSelfContained(t *testing.T) {
	t.Parallel()
	routerBody := skillBodyFromTemplates(t, templateAgenticEngineering, "agentic-engineering")
	require.Contains(t, routerBody, "references/close.md")
	require.Contains(t, routerBody, "plan-approved-by")

	router := requireSkillTemplate(t, mustLoadStarterSkills(t), "agentic-engineering")
	closure := string(requireSkillTemplateFile(t, router, "references/close.md").Content)
	for _, contract := range []string{"rzm agentic-engineering effort-close", "--dry-run false --plan", "## Owed Checks", "assignee::", "before its pull request opens"} {
		require.Contains(t, closure, contract)
	}
}

func TestAgenticEngineeringCoreOwnsUniversalLeverage(t *testing.T) {
	t.Parallel()
	core, err := loadSkillTemplates()
	require.NoError(t, err)
	rhizome := requireSkillTemplate(t, core, "rhizome")
	body := string(requireSkillTemplateFile(t, rhizome, "SKILL.md").Content)
	require.Contains(t, body, "references/reports-and-health.md")

	bindings := string(requireSkillTemplateFile(t, rhizome, "references/documentation-bindings.md").Content)
	for _, want := range []string{"doc-stack", "CONTEXT.md", "retrieval critique"} {
		require.Contains(t, bindings, want)
	}
	reports := string(requireSkillTemplateFile(t, rhizome, "references/reports-and-health.md").Content)
	for _, want := range []string{"similarity", "complexity", "hotspot", "dependency direction"} {
		require.Contains(t, reports, want)
	}
}

func TestLegacyAssessmentOptionalAddonOwnsEngagementTriad(t *testing.T) {
	t.Parallel()
	globalSkills, err := loadSkillTemplates()
	require.NoError(t, err)
	require.Len(t, globalSkills, 1, "only the core rhizome router skill should ship universally")
	require.Equal(t, coreRhizomeSkillName, globalSkills[0].Name)

	actionItemSkills, err := loadStarterSkillTemplates(templateActionItems)
	require.NoError(t, err)
	for _, skill := range actionItemSkills {
		require.NotEqual(t, "assumption-tracker", skill.Name)
	}

	registry, err := loadStarterTemplateMetadataRegistry()
	require.NoError(t, err)
	meta, ok := registry["legacy-assessment"]
	require.True(t, ok)
	require.True(t, meta.OptionalAddon)
	require.Equal(t, []string{templateActionItems}, meta.Requires)

	legacySkills, err := loadStarterSkillTemplates("legacy-assessment")
	require.NoError(t, err)
	requireSkillTemplateFile(t, requireSkillTemplate(t, legacySkills, "legacy-codebase-assessor"), "SKILL.md")
	requireSkillTemplateFile(t, requireSkillTemplate(t, legacySkills, "client-harness-builder"), "SKILL.md")
	requireSkillTemplateFile(t, requireSkillTemplate(t, legacySkills, "assumption-tracker"), "SKILL.md")
}

func mustLoadStarterSkills(t *testing.T) []skilloverlay.Skill {
	t.Helper()
	skills, err := loadStarterSkillTemplates(templateAgenticEngineering)
	require.NoError(t, err)
	return skills
}

func TestMarkdownSkillTemplatesWarnOnEscapedWikilinkExamples(t *testing.T) {
	t.Parallel()
	paths := []string{
		filepath.Join("templates", "skills", "markdown", "rhizome", "SKILL.md"),
		filepath.Join("templates", "skills", "markdown", "rhizome", "references", "structured-markdown.md"),
		filepath.Join("templates", "skills", "markdown", "rhizome", "references", "skill-authoring.md"),
	}
	for _, p := range paths {
		body, err := os.ReadFile(p)
		require.NoError(t, err)
		text := string(body)
		if strings.Contains(text, "\\[\\[") {
			require.Containsf(t, text, "without the backslashes", "%s uses escaped wikilink examples without a copy-safety warning", p)
		}
	}
}

func TestMarkdownSkillTemplatesUseSetupContracts(t *testing.T) {
	t.Parallel()
	ontologySkillPath := filepath.Join("templates", "skills", "markdown", "rhizome", "SKILL.md")
	ontologySkill, err := os.ReadFile(ontologySkillPath)
	require.NoError(t, err)
	require.LessOrEqual(t, len(strings.Split(string(ontologySkill), "\n")), 80, "rhizome SKILL.md should route to references instead of inlining command manuals")
	require.Contains(t, string(ontologySkill), "## Classify, then route")
	require.Contains(t, string(ontologySkill), "references/ontology-authoring.md")

	schemaAuthoringPath := filepath.Join("templates", "skills", "markdown", "rhizome", "references", "ontology-authoring.md")
	schemaAuthoring, err := os.ReadFile(schemaAuthoringPath)
	require.NoError(t, err)
	require.NotContains(t, string(schemaAuthoring), "@answerCard")
	require.Contains(t, string(schemaAuthoring), "high-risk route")
	require.Contains(t, string(schemaAuthoring), "content migration")
}

func TestCoreSkillCreatorStaysTokenDense(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile(filepath.Join("templates", "skills", "markdown", "rhizome", "references", "skill-authoring.md"))
	require.NoError(t, err)
	require.LessOrEqual(t, len(strings.Split(string(body), "\n")), 40)
}

func TestSkillTemplateReferencesAndRecipesAreReachable(t *testing.T) {
	t.Parallel()
	recipes := map[string]bool{}
	for _, template := range []string{templateCore, templateActionItems, templateAgenticEngineering, templateComplexDomain, "ao-kb", "kb", "legacy-assessment"} {
		for id := range starterQueryRecipeIDs(t, template) {
			recipes[id] = true
		}
	}

	coreSkills, err := loadSkillTemplates()
	require.NoError(t, err)
	evidence := requireSkillTemplateFile(t, requireSkillTemplate(t, coreSkills, coreRhizomeSkillName), "references/evidence-and-composition.md")
	require.True(t, evidence.IsMarkdown)
	require.NotEmpty(t, strings.TrimSpace(string(evidence.Content)))
	requireReachableSkillBundle(t, coreSkills, recipes)

	for _, template := range []string{templateActionItems, templateAgenticEngineering, templateComplexDomain, "ao-kb", "kb", "legacy-assessment"} {
		skills, err := loadStarterSkillTemplates(template)
		require.NoError(t, err)
		requireReachableSkillBundle(t, skills, recipes)
	}
}

func requireReachableSkillBundle(t *testing.T, skills []skilloverlay.Skill, recipes map[string]bool) {
	t.Helper()
	for _, skill := range skills {
		require.LessOrEqual(t, len(skill.Name), 64)
		body := normalizeTemplateNewlines(string(requireSkillTemplateFile(t, skill, "SKILL.md").Content))
		require.Contains(t, body, "\nname: "+skill.Name+"\n")
		description := frontmatterValue(body, "description")
		require.NotEmpty(t, description, "skill %s should have a description", skill.Name)
		require.LessOrEqualf(t, len(description), 1024, "skill %s description exceeds discovery limit", skill.Name)
		for _, file := range skill.Files {
			fileBody := normalizeTemplateNewlines(string(file.Content))
			for _, reference := range referencedSkillTemplatePaths(fileBody) {
				requireSkillTemplateFile(t, skill, reference)
			}
			for _, id := range recipeIDsReferencedIn(fileBody) {
				require.Truef(t, recipes[id], "skill %s file %s references unknown query recipe %q", skill.Name, file.Path, id)
			}
		}
	}
}

func normalizeTemplateNewlines(body string) string {
	return strings.ReplaceAll(body, "\r\n", "\n")
}

func referencedSkillTemplatePaths(body string) []string {
	pattern := regexp.MustCompile(`references/[A-Za-z0-9_./-]+`)
	seen := map[string]struct{}{}
	var paths []string
	for _, match := range pattern.FindAllString(body, -1) {
		if strings.HasSuffix(match, "/") {
			continue
		}
		if _, ok := seen[match]; ok {
			continue
		}
		seen[match] = struct{}{}
		paths = append(paths, match)
	}
	sort.Strings(paths)
	return paths
}

func skillBodyFromTemplates(t *testing.T, template, name string) string {
	t.Helper()
	skills, err := loadStarterSkillTemplates(template)
	require.NoError(t, err)
	return string(requireSkillTemplateFile(t, requireSkillTemplate(t, skills, name), "SKILL.md").Content)
}

func starterQueryRecipeIDs(t *testing.T, template string) map[string]bool {
	t.Helper()
	files, err := loadStarterQueryRecipeTemplates(template)
	require.NoError(t, err)
	out := map[string]bool{}
	for _, file := range files {
		for _, line := range strings.Split(string(file.Content), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "id: ") {
				out[strings.TrimSpace(strings.TrimPrefix(trimmed, "id: "))] = true
			}
		}
	}
	return out
}

func recipeIDsReferencedIn(body string) []string {
	var ids []string
	for _, line := range strings.Split(body, "\n") {
		for {
			idx := strings.Index(line, "--id ")
			if idx == -1 {
				break
			}
			rest := strings.TrimSpace(line[idx+len("--id "):])
			if rest == "" {
				break
			}
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				break
			}
			// A `<id>` placeholder names no recipe.
			if id := strings.Trim(fields[0], "`'\".,;:()[]"); !strings.HasPrefix(id, "<") {
				ids = append(ids, id)
			}
			line = rest[len(fields[0]):]
		}
	}
	return ids
}

func frontmatterValue(body, key string) string {
	fm, err := markdownsyntax.ExtractFrontmatter(body)
	if err != nil || fm == nil {
		return ""
	}
	if value, ok := fm[key].(string); ok {
		return value
	}
	return ""
}

// TestStarterDirectoriesGroupAssetsByDestination pins the starter source
// layout: loaders read only these entries, so anything else would be silently
// dropped from installs.
func TestStarterDirectoriesGroupAssetsByDestination(t *testing.T) {
	t.Parallel()
	allowed := map[string][]string{
		".":      {"agents", "module", "repo", "template.yaml"},
		"agents": {"AGENTS.md", "skill-overlays", "skills"},
		"module": {"ontology", "recipes", "views", "tasks", "scripts", "actions"},
	}
	for _, template := range []string{templateCore, templateActionItems, templateAgenticEngineering, templateComplexDomain} {
		t.Run(template, func(t *testing.T) {
			for dir, names := range allowed {
				entries, err := agentHelperTemplates.ReadDir(path.Join("templates", "starters", template, dir))
				require.NoError(t, err)
				for _, entry := range entries {
					require.Contains(t, names, entry.Name(), "unexpected starter entry %s/%s", dir, entry.Name())
				}
			}
			files, err := loadStarterTemplates(template)
			require.NoError(t, err)
			require.NotEmpty(t, files, "starter %q must retain its repo docs", template)
		})
	}
}

// TestStarterOntologySchemasAreTemplateNamed keeps files collision-safe while
// allowing agentic-engineering's specification-domain schema to retain its
// accurate historical `spec-driven.graphql` filename.
func TestStarterOntologySchemasAreTemplateNamed(t *testing.T) {
	t.Parallel()
	for _, template := range []string{templateAgenticEngineering} {
		template := template
		t.Run(template, func(t *testing.T) {
			files, err := loadStarterOntologyTemplates(template)
			require.NoError(t, err)
			require.NotEmpty(t, files, "%s template should ship at least one .graphql", template)

			for _, file := range files {
				require.False(t, strings.EqualFold(file.Path, "schema.graphql"),
					"starter %q must rename schema.graphql to a template-specific name to avoid cross-template collisions", template)
				if template == templateAgenticEngineering {
					require.Equal(t, "spec-driven.graphql", file.Path,
						"the ontology remains specification-domain accurate after the starter rename")
					continue
				}
				require.True(t, strings.HasPrefix(file.Path, template),
					"starter %q ontology file %q should be prefixed with the template name", template, file.Path)
			}
		})
	}
}

// TestStarterTemplateScaffoldsHaveNoCrossTemplateConflicts walks every
// destination path each starter would write, grouped by the relative path
// inside the project, and fails when two templates target the same path with
// different bytes. Identical-byte overlap is allowed (and de-duplicated) so
// shared boilerplate stays fine. This is the safety net the user asked for:
// catches collisions like `.rhizome/ontology/schema.graphql` before they let
// one template silently overwrite another.
func TestStarterTemplateScaffoldsHaveNoCrossTemplateConflicts(t *testing.T) {
	t.Parallel()
	type plannedFile struct {
		template string
		content  []byte
		legacy   bool
	}
	plans := make(map[string][]plannedFile)

	registry, err := loadStarterTemplateMetadataRegistry()
	require.NoError(t, err)
	var templates []string
	for template := range registry {
		templates = append(templates, template)
	}
	sort.Strings(templates)
	for _, template := range templates {
		moduleFiles, err := starterModuleFiles(template)
		require.NoError(t, err)
		for _, file := range moduleFiles {
			// The flat path is where migration finds the copy init installed
			// before modules, so it must name one starter's file too.
			if file.target != "" {
				plans[file.target] = append(plans[file.target], plannedFile{template: template, content: file.content})
			}
			if file.legacy != "" {
				plans[file.legacy] = append(plans[file.legacy], plannedFile{template: template, content: file.content, legacy: true})
			}
		}

		docFiles, err := loadStarterTemplates(template)
		require.NoError(t, err)
		for _, file := range docFiles {
			target := file.Path
			plans[target] = append(plans[target], plannedFile{template: template, content: file.Content})
		}
	}

	var conflicts []string
	for target, planned := range plans {
		if len(planned) < 2 {
			continue
		}
		for i := 0; i < len(planned); i++ {
			for j := i + 1; j < len(planned); j++ {
				a, b := planned[i], planned[j]
				if bytes.Equal(a.content, b.content) {
					continue
				}
				// `kb` is a post-modules standalone replacement for `ao-kb` and never
				// coexists with it or ships pre-module flat copies, so their shared
				// flat-layout migration paths are not a cross-template conflict.
				if a.legacy && b.legacy && ((a.template == "ao-kb" && b.template == "kb") || (a.template == "kb" && b.template == "ao-kb")) {
					continue
				}
				conflicts = append(conflicts, fmt.Sprintf(
					"%s: templates %s and %s write different content",
					target, a.template, b.template,
				))
				break
			}
		}
	}
	sort.Strings(conflicts)
	require.Empty(t, conflicts,
		"templates may not target the same path with differing content; either rename per template or unify the file:\n  %s",
		strings.Join(conflicts, "\n  "),
	)
}

func TestCoreRhizomeSkillRoutesToDirectFocusedReferences(t *testing.T) {
	t.Parallel()
	skills, err := loadSkillTemplates()
	require.NoError(t, err)

	skillBody := func(name string) string {
		t.Helper()
		for _, skill := range skills {
			if skill.Name != name {
				continue
			}
			for _, file := range skill.Files {
				if file.Path == "SKILL.md" {
					return string(file.Content)
				}
			}
			t.Fatalf("skill %q missing SKILL.md", name)
		}
		t.Fatalf("core skill %q not found", name)
		return ""
	}

	body := skillBody("rhizome")
	require.Contains(t, body, "Classify, then route")
	require.Contains(t, body, "rzm agent start --intent")
	require.Contains(t, body, "rzm agent")
	require.NotContains(t, body, "agent start --profile")
	require.NotContains(t, body, "agent start --ontology")

	var rhizomeSkill skilloverlay.Skill
	foundRhizome := false
	for _, skill := range skills {
		if strings.HasPrefix(skill.Name, "rhizome") {
			require.Equal(t, "rhizome", skill.Name, "retired core Rhizome skills must not remain installed")
		}
		if skill.Name == "rhizome" {
			rhizomeSkill = skill
			foundRhizome = true
		}
	}
	require.True(t, foundRhizome)
	expectedRefs := []string{
		"automation.md",
		"code-mode-details.md",
		"code-mode.md",
		"companion-skills.md",
		"configuration.md",
		"custom-views.md",
		"custom-views/example.md",
		"custom-views/experience-design.md",
		"custom-views/experiences.md",
		"custom-views/kit-api.md",
		"custom-views/ledger.md",
		"custom-views/module-example.md",
		"custom-views/mounted-example.md",
		"customization.md",
		"diagnostics.md",
		"documentation-bindings.md",
		"evidence-and-composition.md",
		"file-context.md",
		"index-scope.md",
		"indexing-and-freshness.md",
		"installation-and-integration.md",
		"markdown-mutations.md",
		"onboarding.md",
		"ontology-authoring.md",
		"ontology-usage.md",
		"reports-and-health.md",
		"search-and-code-evidence.md",
		"sessions.md",
		"setup-and-starters.md",
		"skill-authoring.md",
		"skill-evaluation.md",
		"skill-scripts.md",
		"structured-markdown.md",
		"usage.md",
		"validation-and-repair.md",
		"views.md",
	}
	var actualRefs []string
	for _, file := range rhizomeSkill.Files {
		content := string(file.Content)
		if !strings.HasPrefix(file.Path, "references/custom-views/") {
			require.NotContains(t, content, "![[", file.Path)
		}
		if strings.HasPrefix(file.Path, "references/") {
			actualRefs = append(actualRefs, strings.TrimPrefix(file.Path, "references/"))
		}
		if file.Path == "references/installation-and-integration.md" {
			require.NotContains(t, content, "<project-root>/bin/rzm init")
		}
		if file.Path == "references/search-and-code-evidence.md" {
			require.Contains(t, content, "`--include-content false`")
			require.Contains(t, content, "`--include-content true --input \"<literal-path>\"`")
		}
	}
	sort.Strings(actualRefs)
	require.Equal(t, expectedRefs, actualRefs)
}

// SPEC-0080 US8-AC7: starter facts reach the core skill as live catalog data,
// so no bundled starter's id or name may appear in it.
func TestCoreRhizomeSkillNamesNoBundledStarter(t *testing.T) {
	t.Parallel()
	registry, err := loadStarterTemplateMetadataRegistry()
	require.NoError(t, err)
	require.NotEmpty(t, registry)
	var terms []string
	for _, meta := range registry {
		for _, term := range []string{meta.ID, meta.Name} {
			term = strings.ToLower(strings.TrimSpace(term))
			if term != "" && term != "core" {
				terms = append(terms, term)
			}
		}
	}
	sort.Strings(terms)

	kbStarterPattern := regexp.MustCompile(`\bkb\b`)
	skills, err := loadSkillTemplates()
	require.NoError(t, err)
	checked := 0
	for _, skill := range skills {
		if skill.Name != "rhizome" {
			continue
		}
		for _, file := range skill.Files {
			if strings.HasPrefix(file.Path, "references/custom-views/") {
				continue
			}
			raw := string(file.Content)
			content := strings.ToLower(raw)
			for _, term := range terms {
				if term == "kb" {
					// Match lowercase standalone word `kb` so kilobyte units ("10 KB") and substrings ("checkbox") do not false-positive.
					require.Falsef(t, kbStarterPattern.MatchString(raw), "core skill file %s names bundled starter %q", file.Path, term)
					continue
				}
				require.Falsef(t, strings.Contains(content, term), "core skill file %s names bundled starter %q", file.Path, term)
			}
			checked++
		}
	}
	require.Greater(t, checked, 1)
}

func TestStarterManagedAgentBlocksStayLean(t *testing.T) {
	t.Parallel()
	registry, err := loadStarterTemplateMetadataRegistry()
	require.NoError(t, err)
	require.NotEmpty(t, registry)

	for id := range registry {
		block, err := renderStarterManagedAgentDoc(id)
		require.NoError(t, err, id)
		require.NotEmpty(t, block.content, "starter %q managed block should not be empty", id)
		require.LessOrEqualf(t, len(block.content), 650, "starter %q managed AGENTS.md block (%d B) exceeds always-on root budget; move detail into its SKILL.md", id, len(block.content))
	}
}
