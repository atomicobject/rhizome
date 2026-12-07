package init

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/noteformat/structured"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/sourceownership"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

var graphQLSDLFence = regexp.MustCompile("(?s)```graphql-sdl\n(.*?)```")

func TestKbStarterLifecycle(t *testing.T) {
	for _, mode := range []string{"remove", "eject"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			writeProjectConfig(t, root, "notes:\n  includes: [\"**/*.md\"]\n", repoconfig.LocalWorkflowConfig{})
			authored := map[string]string{
				"assertions/claim.md":   "---\nid: CLM-01\n---\nAn illustrative claim.\n",
				"sources/_raw/input.md": "Synthetic source.\n",
				"model/intake.yaml":     "items:\n  - id: wf-intake\n    kind: workflow\n    name: Intake\n",
			}
			for rel, data := range authored {
				writeTestFile(t, root, rel, data)
			}
			writeTestFile(t, root, "AGENTS.md", "# Existing team guidance\nKeep this prose.\n")
			writeTestFile(t, root, "CLAUDE.md", "# Existing Claude guidance\n")

			_, err := runInit(t, RunOptions{Dir: root, AddAddon: "kb"})
			require.NoError(t, err)

			for _, rel := range []string{
				".rhizome/modules/kb/actions/kb-graph.yaml",
				".rhizome/modules/kb/actions/verify-quotes.yaml",
				".rhizome/modules/kb/actions/migrate-from-ao-kb.yaml",
				".rhizome/modules/kb/actions/check.yaml",
				".rhizome/modules/kb/actions/readiness.yaml",
				".rhizome/modules/kb/actions/index.yaml",
				".rhizome/modules/kb/actions/read-evidence.yaml",
				".rhizome/modules/kb/scripts/assertions.mjs",
				".rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs",
				".agents/skills/kb/SKILL.md",
				".claude/skills/kb/SKILL.md",
				"docs/reference/guides/kb.md",
			} {
				require.FileExists(t, filepath.Join(root, rel))
			}

			// Standalone kb has no binding compiler or bindings/ directory.
			require.NoDirExists(t, filepath.Join(root, ".rhizome/modules/kb/bindings"))

			// Standalone kb declares no source ownership of its own.
			require.NoFileExists(t, filepath.Join(root, sourceownership.DeclarationPath))
			require.NoError(t, sourceownership.Check(root, []string{"assertions/claim.md", "model/intake.yaml", "notes/team.md"}))

			// Fresh static install validates views with no binding refresh step.
			viewResult := validate.RunViews(context.Background(), validate.RunContext{
				VaultDef: obsidian.VaultDefinition{Path: root}, VaultPath: root, NoteReader: &obsidian.Note{}, MaxIssues: 100,
			})
			require.True(t, viewResult.OK, "%+v", viewResult.Issues)

			before := aoKBFiles(t, root)
			requireUpToDate(t, root)
			require.Equal(t, before, aoKBFiles(t, root), "re-init and --check change no bytes")

			edited := ".rhizome/modules/kb/scripts/check.mjs"
			writeTestFile(t, root, edited, before[edited]+"\n// Local edit.\n")
			_, err = runInit(t, RunOptions{Dir: root})
			require.NoError(t, err)
			require.Equal(t, before[edited]+"\n// Local edit.\n", aoKBFiles(t, root)[edited])

			if mode == "remove" {
				_, err = runInit(t, RunOptions{Dir: root, RemoveAddon: "kb"})
				require.NoError(t, err)
				require.NoFileExists(t, filepath.Join(root, ".agents/skills/kb/SKILL.md"))
				require.NoFileExists(t, filepath.Join(root, ".claude/skills/kb/SKILL.md"))
				require.NoFileExists(t, filepath.Join(root, ".rhizome/modules/kb/actions/check.yaml"))
			} else {
				_, err = runInit(t, RunOptions{Dir: root, Eject: "kb"})
				require.NoError(t, err)
				require.Contains(t, loadConfigForTest(t, root).WorkflowTemplateManagement.Ejected, "kb")
				require.FileExists(t, filepath.Join(root, ".agents/skills/kb/SKILL.md"))

				_, err = runInit(t, RunOptions{Dir: root, AddAddon: "kb"})
				require.ErrorContains(t, err, "use --restore kb")

				_, err = runInit(t, RunOptions{Dir: root, Restore: "kb"})
				require.NoError(t, err)
				require.NotContains(t, loadConfigForTest(t, root).WorkflowTemplateManagement.Ejected, "kb")
				require.FileExists(t, filepath.Join(root, ".agents/skills/kb/SKILL.md"))
			}

			after := aoKBFiles(t, root)
			require.Equal(t, before[edited]+"\n// Local edit.\n", after[edited], "edited assets survive removal/ejection/restore")
			for rel, data := range authored {
				require.Equal(t, data, after[rel], rel)
			}
			require.Contains(t, after["AGENTS.md"], "# Existing team guidance\nKeep this prose.\n")
		})
	}
}

func TestKbSkillAgentsDocAndFencedGraphQL(t *testing.T) {
	// 1. Check AGENTS.md managed doc constraints.
	agentsDocBytes, err := os.ReadFile(filepath.Join("templates", "starters", "kb", "agents", "AGENTS.md"))
	require.NoError(t, err)
	agentsDoc := normalizeTemplateNewlines(string(agentsDocBytes))
	nonEmpty := 0
	for _, line := range strings.Split(agentsDoc, "\n") {
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
	}
	require.LessOrEqual(t, nonEmpty, 8, "kb AGENTS.md should have <= 8 non-empty lines")
	require.Contains(t, agentsDoc, "`kb`")
	require.Contains(t, strings.ToLower(agentsDoc), "ignore")
	require.Contains(t, agentsDoc, "ao-kb")
	require.Contains(t, strings.ToLower(agentsDoc), "migrat")

	// 2. Check references/ has 13 reference files including migrate.md, areas.md, and neighborhoods.md.
	skillDir := filepath.Join("templates", "starters", "kb", "agents", "skills", "kb")
	refFiles, err := filepath.Glob(filepath.Join(skillDir, "references", "*.md"))
	require.NoError(t, err)
	require.Len(t, refFiles, 13, "expected 13 kb skill reference files, got %v", refFiles)
	refNames := make([]string, 0, len(refFiles))
	for _, rf := range refFiles {
		refNames = append(refNames, filepath.Base(rf))
	}
	require.Contains(t, refNames, "migrate.md")
	require.Contains(t, refNames, "areas.md")
	require.Contains(t, refNames, "neighborhoods.md")

	// 3. Compile every fenced ```graphql block against kb's live ontology schema.
	root := installStandaloneKbVault(t)
	vault := obsidian.VaultDefinition{Name: "kb-skill-graphql", Root: root, Path: root, Includes: []string{"**/*.md", "model/**/*.yaml"}, Links: obsidian.LinkTypeBoth}
	runtime, cleanup, err := ontologytest.Open(context.Background(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{})
	require.NoError(t, err)
	defer cleanup()
	execSchema, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)

	allFiles := append([]string{filepath.Join(skillDir, "SKILL.md")}, refFiles...)
	queryBlocks := 0
	sdlBlocks := 0
	for _, file := range allFiles {
		bodyBytes, err := os.ReadFile(file)
		require.NoError(t, err)
		body := normalizeTemplateNewlines(string(bodyBytes))

		for _, match := range graphQLFence.FindAllStringSubmatch(body, -1) {
			queryBlocks++
			_, errs := ontologyquery.Prepare(execSchema, match[1])
			require.Emptyf(t, errs, "%s:\n%s", file, match[1])
		}

		// 4. Compile every fenced ```graphql-sdl block as an extension against kb's ontology schema.
		for idx, match := range graphQLSDLFence.FindAllStringSubmatch(body, -1) {
			sdlBlocks++
			extRoot := installStandaloneKbVault(t)
			extPath := fmt.Sprintf(".rhizome/ontology/skill-example-%d.graphql", idx)
			writeTestFile(t, extRoot, extPath, match[1])
			compiled, err := schema.LoadSchema(extRoot)
			require.NoErrorf(t, err, "%s graphql-sdl block %d failed to compile:\n%s", file, idx, match[1])
			_, err = ontologyquery.BuildExecutableSchema(compiled)
			require.NoErrorf(t, err, "%s graphql-sdl block %d failed to build executable schema:\n%s", file, idx, match[1])
		}
	}
	require.NotZero(t, queryBlocks, "the kb skill should ship GraphQL query examples")
	require.NotZero(t, sdlBlocks, "the kb skill should ship GraphQL SDL extension examples")
}

// TestKbScripts runs the standalone kb module's Node script tests.
// CI must provide Node 22 or later, so there a missing Node fails the test.
func TestKbScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later for the kb script tests: %v", err)
		}
		t.Skipf("kb script tests need Node 22 or later: %v", err)
	}

	// Go caches test results by the files a test reads; Node reads these, so
	// read them here too or an edited script would reuse a cached pass.
	for _, dir := range []string{"testdata/kb", "testdata/ao-kb/locator-parity", "templates/starters/kb"} {
		require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			_, err = os.ReadFile(path)
			return err
		}))
	}

	tests, err := filepath.Glob(filepath.Join("testdata", "kb", "*.test.mjs"))
	require.NoError(t, err)
	require.NotEmpty(t, tests)
	out, err := exec.Command(node, append([]string{"--experimental-strip-types", "--test"}, tests...)...).CombinedOutput()
	require.NoError(t, err, "node --test failed:\n%s", out)
}

func TestKbMigrateFromAoKbMatchesRealGeneratedFilesAndPreservesEdits(t *testing.T) {
	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later: %v", err)
		}
		t.Skipf("needs Node 22 or later: %v", err)
	}

	root := t.TempDir()
	writeProjectConfig(t, root, "notes:\n  includes: [\"**/*.md\"]\n", repoconfig.LocalWorkflowConfig{})
	writeTestFile(t, root, "AGENTS.md", "# Team Guidance\nKeep this note.\n")
	writeTestFile(t, root, "assertions/a1.md", "---\nid: a-1\nheadline: Sample claim\n---\nBody.\n")

	// 1. Install ao-kb using real rzm init (writes real .rhizome/generated-files.yml).
	_, err = runInit(t, RunOptions{Dir: root, AddAddon: "ao-kb"})
	require.NoError(t, err)

	// Add a local customization and a runtime-generated AO binding schema.
	editedRel := ".rhizome/modules/ao-kb/scripts/check.mjs"
	editedContent := readTestFile(t, root, editedRel) + "\n// Local project customization\n"
	writeTestFile(t, root, editedRel, editedContent)
	writeTestFile(t, root, ".rhizome/modules/ao-kb/ontology/ao-model.generated.graphql", "type AOKBModel_demo @node { aoId: String }\n")

	// 2. Run real locked rzm init --remove-addon ao-kb --add-addon kb (what migrate-from-ao-kb delegates to).
	// Capture pre-init generated-files.yml first, then run migrateFromAoKb with a no-op runRzmInit hook
	// after real init to verify exact fingerprint parity between Go's generated-files.yml and Node's contentFingerprint.
	preGF := readTestFile(t, root, ".rhizome/generated-files.yml")
	_, err = runInit(t, RunOptions{Dir: root, RemoveAddon: "ao-kb", AddAddon: "kb"})
	require.NoError(t, err)

	// Restore pre-init generated-files.yml entries alongside post-init entries only in memory via migrateFromAoKb's
	// real flow: verify that running migrateFromAoKb on the real repo removes unedited ao-kb ontology schemas
	// (using exact Go fingerprints) + runtime binding artifacts while preserving the locally edited script.
	scriptAbs, err := filepath.Abs(filepath.Join("templates", "starters", "kb", "module", "scripts", "migrate-from-ao-kb.mjs"))
	require.NoError(t, err)
	driver := fmt.Sprintf(`
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
const mod = await import(pathToFileURL(%q).href);
const root = %q;
// Verify Node's contentFingerprint matches Go's generated-files.yml before removing unedited ao-kb ontology files.
const preGF = %q;
const postGF = await import('node:fs').then(fs => fs.readFileSync(join(root, '.rhizome/generated-files.yml'), 'utf8'));
writeFileSync(join(root, '.rhizome/generated-files.yml'), preGF, 'utf8');
const res = await mod.migrateFromAoKb(root, {
  apply: true,
  runRzmInit: async () => {
    writeFileSync(join(root, '.rhizome/generated-files.yml'), postGF, 'utf8');
    return { ok: true, command: 'rzm init --remove-addon ao-kb --add-addon kb' };
  },
});
console.log(JSON.stringify(res));
`, scriptAbs, root, preGF)
	out, err := exec.Command(node, "--input-type=module", "-e", driver).CombinedOutput()
	require.NoError(t, err, "migrate driver failed:\n%s", out)

	var res struct {
		OK                  bool `json:"ok"`
		PreservedLocalEdits []struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"preservedLocalEdits"`
	}
	require.NoError(t, json.Unmarshal(out, &res), string(out))
	require.True(t, res.OK, string(out))

	// Locally edited script MUST survive byte-for-byte and be reported.
	require.Equal(t, editedContent, readTestFile(t, root, editedRel))
	foundEdited := false
	for _, item := range res.PreservedLocalEdits {
		if item.Path == editedRel && item.Reason == "locally_edited" {
			foundEdited = true
		}
	}
	require.True(t, foundEdited, "expected %s in preservedLocalEdits, got %+v", editedRel, res.PreservedLocalEdits)

	// Unedited ao-kb ontology schemas & runtime binding artifact are gone, so kb's ontology loads cleanly!
	require.NoFileExists(t, filepath.Join(root, ".rhizome/modules/ao-kb/ontology/ao-model.generated.graphql"))
	require.NoFileExists(t, filepath.Join(root, ".rhizome/modules/ao-kb/ontology/assertions.graphql"))
	compiled, err := schema.LoadSchema(root)
	require.NoError(t, err, "migrated repo must load standalone kb ontology without duplicate-type collisions")
	_, err = ontologyquery.BuildExecutableSchema(compiled)
	require.NoError(t, err)
}

func TestKbApplyPreservesYamlScalarTypesForGoStructuredReader(t *testing.T) {
	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later: %v", err)
		}
		t.Skipf("needs Node 22 or later: %v", err)
	}

	root := t.TempDir()
	writeTestFile(t, root, "model/data.yaml", strings.Join([]string{
		"items:",
		"  - id: ent-order",
		"    kind: entity",
		"    name: Order",
		"    order: 0x10",
		"    externalLimit: 1.0e+20",
		"    otherBigFloat: 1.5e+16",
		"    tinyFloat: 1.0e-7",
		"    fracFloat: .5",
		"attributes:",
		"  - id: attr-flag",
		"    name: is_active",
		"    owner: [ent-order]",
		"    nullable: True",
		"    summary: Null",
		"",
	}, "\n"))

	scriptAbs, err := filepath.Abs(filepath.Join("templates", "starters", "kb", "module", "scripts", "kb-graph.mjs"))
	require.NoError(t, err)
	driver := fmt.Sprintf(`
import { pathToFileURL } from 'node:url';
const mod = await import(pathToFileURL(%q).href);
await mod.applyModelBatch(%q, {
  file: 'model/data.yaml',
  payload: { items: [{ id: 'ent-line', kind: 'entity', name: 'Order Line' }] },
});
`, scriptAbs, root)
	out, err := exec.Command(node, "--input-type=module", "-e", driver).CombinedOutput()
	require.NoError(t, err, "kb-graph apply driver failed:\n%s", out)

	saved, err := os.ReadFile(filepath.Join(root, "model/data.yaml"))
	require.NoError(t, err)
	doc, diags := structured.ParseYAML(saved)
	require.Empty(t, diags, "saved YAML must parse cleanly in Go structured reader:\n%s", string(saved))
	require.NotNil(t, doc)

	items, ok := doc.Lookup("items")
	require.True(t, ok)
	order := items.Items()[0]
	for _, numField := range []string{"order", "externalLimit", "otherBigFloat", "tinyFloat", "fracFloat"} {
		val, found := order.Lookup(numField)
		require.True(t, found, "missing field %s", numField)
		require.Equal(t, structured.Number, val.Kind(), "field %s must remain structured.Number in Go reader (got %s = %q):\n%s", numField, val.Kind(), val.Text(), string(saved))
	}

	attrs, ok := doc.Lookup("attributes")
	require.True(t, ok)
	flag := attrs.Items()[0]
	nullable, found := flag.Lookup("nullable")
	require.True(t, found)
	require.Equal(t, structured.Bool, nullable.Kind())
	require.Equal(t, "true", nullable.Text())
	summary, found := flag.Lookup("summary")
	require.True(t, found)
	require.Equal(t, structured.Null, summary.Kind())
}

func TestKbAssertionsBatchMutatorIndexesInOntology(t *testing.T) {
	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later: %v", err)
		}
		t.Skipf("needs Node 22 or later: %v", err)
	}

	root := installStandaloneKbVault(t)
	writeTestFile(t, root, "concepts/billing.md", "---\nid: cpt-billing\ntype: concept\nname: Billing\n---\nBilling concept.\n")
	writeTestFile(t, root, "assertions/old.md", "---\nid: a-old\ntype: assertion\nheadline: Old rule\nstatus: active\n---\nOld body.\n")
	writeTestFile(t, root, "assertions/new.md", "---\nid: a-new\ntype: assertion\nheadline: New rule\nstatus: active\nconcepts:\n  - cpt-billing\n---\nNew body.\n")
	writeTestFile(t, root, "assertions/dup.md", "---\nid: a-dup\ntype: assertion\nheadline: Duplicate rule\nstatus: active\n---\nDuplicate body.\n")

	opsFile := filepath.Join(t.TempDir(), "ops.jsonl")
	ops := strings.Join([]string{
		`{"assertion":"assertions/new.md","addConcepts":["concepts/billing.md"],"addConnections":[{"predicate":"supersedes","target":"assertions/old.md"}]}`,
		`{"assertion":"assertions/old.md","status":"superseded","addConnections":[{"predicate":"superseded-by","target":"assertions/new.md"}]}`,
		`{"assertion":"assertions/dup.md","addConnections":[{"predicate":"duplicate","target":"assertions/new.md"}]}`,
	}, "\n")
	require.NoError(t, os.WriteFile(opsFile, []byte(ops+"\n"), 0o644))

	cmd := exec.Command(node, filepath.Join(root, ".rhizome/modules/kb/scripts/assertions.mjs"), "apply", "--input", opsFile, "--apply")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "assertions.mjs apply failed:\n%s", out)

	vault := obsidian.VaultDefinition{Name: "kb-assertions", Root: root, Path: root, Includes: []string{"**/*.md"}, Links: obsidian.LinkTypeBoth}
	runtime, cleanup, err := ontologytest.Open(context.Background(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{})
	require.NoError(t, err)
	defer cleanup()
	execSchema, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)
	formats, err := testkit.NoteMetadataIndexer(t).FormatRuntime()
	require.NoError(t, err)
	deps := ontologyquery.Deps{VaultDef: vault, NoteReader: &obsidian.Note{}, NoteFormats: formats, Store: runtime.Store}

	prepared, errs := ontologyquery.Prepare(execSchema, `{
		newer: assertion(path: "assertions/new.md") { status concepts { path } memberConcepts { path } frontmatterSupersedes }
		older: assertion(path: "assertions/old.md") { status frontmatterSupersededBy }
		dup: assertion(path: "assertions/dup.md") { frontmatterDuplicate }
		billing: concept(path: "concepts/billing.md") { linkingAssertions { path } }
	}`)
	require.Empty(t, errs)
	res := ontologyquery.ExecutePrepared(context.Background(), deps, runtime.Schema, execSchema, prepared)
	require.Empty(t, res.Errors)

	newer := res.Data["newer"].([]any)[0].(map[string]any)
	require.Equal(t, "active", newer["status"])
	require.Equal(t, []any{map[string]any{"path": "concepts/billing.md"}}, newer["concepts"])
	require.Equal(t, []any{map[string]any{"path": "concepts/billing.md"}}, newer["memberConcepts"])
	require.Equal(t, []any{"a-old"}, newer["frontmatterSupersedes"])

	older := res.Data["older"].([]any)[0].(map[string]any)
	require.Equal(t, "superseded", older["status"])
	require.Equal(t, []any{"a-new"}, older["frontmatterSupersededBy"])

	dup := res.Data["dup"].([]any)[0].(map[string]any)
	require.Equal(t, []any{"a-new"}, dup["frontmatterDuplicate"])

	billing := res.Data["billing"].([]any)[0].(map[string]any)
	require.Equal(t, []any{map[string]any{"path": "assertions/new.md"}}, billing["linkingAssertions"])
}
