package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	"github.com/atomicobject/rhizome/pkg/app/queryengine/runtimeproviders"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/ontology/idalloc"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	schemadoc "github.com/atomicobject/rhizome/pkg/ontology/schemadoc"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

func TestAgentIdentifierSuggestionsUseRefreshedSchema(t *testing.T) {
	commandOptions := newRuntimeOptionsForTest(t)

	const initial = `type Spec @node(paths: ["specs/*.md"]) { id: String! @field @identifier(preferred: true, prefix: "SPEC") }`
	const sibling = `
type Archive @node(paths: ["archive/*.md"]) { legacyId: String! @field(source: "legacy-id") @identifier(preferred: true, prefix: "SPEC") }
`
	for _, tc := range []struct {
		name, command, freshSource string
		removeSchema               bool
	}{
		{"next-id", "next-id", "", false},
		{"guide", "ontology-authoring-guide", "", false},
		{"guide schema unavailable", "ontology-authoring-guide", "", true},
		{"guide changed prefix", "ontology-authoring-guide", "id", false},
		{"guide changed prefix and source", "ontology-authoring-guide", "record-key", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				".rhizome/ontology/schema.graphql": initial,
				"specs/one.md":                     "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n# One\n",
				"archive/two.md":                   "---\nlegacy-id: SPEC-0002\naliases: [SPEC-0002]\n---\n# Two\n",
			}
			if tc.freshSource != "" {
				files["specs/one.md"] = "---\nid: REQ-0007\nrecord-key: REQ-0007\naliases: [REQ-0007]\n---\n# One\n"
			}
			vault := setupAgentTestVault(t, files)
			original, err := ontoschema.LoadSchema(vault.path)
			require.NoError(t, err)
			schemaPath := filepath.Join(vault.path, ".rhizome/ontology/schema.graphql")
			if tc.removeSchema {
				require.NoError(t, os.Rename(schemaPath, schemaPath+".disabled"))
			} else {
				fresh := initial + sibling
				if tc.freshSource != "" {
					fresh = `type Spec @node(paths: ["specs/*.md"]) { id: String! @field(source: "` + tc.freshSource + `") @identifier(preferred: true, prefix: "REQ") }`
				}
				require.NoError(t, os.WriteFile(schemaPath, []byte(fresh), 0644))
			}
			ctx := vaultconfig.WithEnv(context.Background(), vault.env)
			var stdout string
			if tc.command == "next-id" {
				var stderr string
				var runErr error
				stdout, stderr, runErr = runRootCLI(t, ctx, []string{"agent", tc.command, "--vault", vault.name, "--type", "Spec"})
				require.NoError(t, runErr)
				require.Empty(t, stderr)
			} else {
				// The rendering stage already holds the old schema. Runtime
				// publication must supply one current schema for prose and IDs.
				oldName := commandOptions.vaultName
				commandOptions.vaultName = vault.name
				t.Cleanup(func() { commandOptions.vaultName = oldName })
				current, lookup, cleanup := commandOptions.authoringGuideIDLookup(ctx, original, []string{"Spec"})
				defer cleanup()
				stdout, err = schemadoc.RenderGuideMarkdown(current, schemadoc.GuideOptions{Types: []string{"Spec"}, ResolveCompanion: runtimeproviders.CompanionResolver(nil), LookupID: lookup})
				require.NoError(t, err)
			}
			if tc.removeSchema {
				require.Contains(t, stdout, "# Ontology Authoring Guide")
				require.Contains(t, stdout, "## Spec")
				require.NotContains(t, stdout, "next available id:")
				return
			}
			current, err := ontoschema.LoadSchema(vault.path)
			require.NoError(t, err)
			require.NotEqual(t, original.Hash, current.Hash)
			store, err := semdb.Open(filepath.Join(vault.path, ".rhizome", "db.sqlite"))
			require.NoError(t, err)
			defer store.Close()
			state, err := store.GetOntologySchemaState(vaultconfig.WithEnv(context.Background(), vault.env))
			require.NoError(t, err)
			require.Equal(t, current.Hash, state.SchemaHash)
			if tc.freshSource != "" {
				next, err := idalloc.Allocate(vaultconfig.WithEnv(context.Background(), vault.env), current, store, "Spec")
				require.NoError(t, err)
				require.Equal(t, "REQ-0008", next.Next)
				require.Contains(t, stdout, "next available id: `REQ-0008`")
				require.Contains(t, stdout, `"prefix":"REQ"`)
				require.NotContains(t, stdout, `"prefix":"SPEC"`)
				require.Contains(t, stdout, "frontmatter key `"+tc.freshSource+"`")
				require.Contains(t, stdout, "\n"+tc.freshSource+": REQ-0008\n")
				return
			}
			owners, err := store.OntologyPathsByType(vaultconfig.WithEnv(context.Background(), vault.env), "Archive", 0)
			require.NoError(t, err)
			require.Equal(t, []string{"archive/two.md"}, owners)
			if tc.command == "next-id" {
				var result idalloc.Result
				require.NoError(t, json.Unmarshal([]byte(stdout), &result))
				require.Equal(t, "SPEC-0003", result.Next)
				require.Equal(t, []string{"Archive"}, result.SharedWith)
				require.Equal(t, 2, result.OwnersScanned)
			} else {
				require.Contains(t, stdout, "next available id: `SPEC-0003`")
				require.Contains(t, stdout, "id: SPEC-0003")
				require.NotContains(t, stdout, "SPEC-0002")
			}
		})
	}
}

func TestAgentNextIDSchemaAdmissionErrors(t *testing.T) {
	for _, tc := range []struct {
		name, schema, message string
	}{
		{"missing", "", "no ontology files found"},
		{"invalid", "type Broken {", ".rhizome/ontology/schema.graphql:1:14: Expected Name, found <EOF>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			if tc.schema != "" {
				files[".rhizome/ontology/schema.graphql"] = tc.schema
			}
			vault := setupAgentTestVault(t, files)
			stdout, stderr, err := runRootCLI(t, vaultconfig.WithEnv(context.Background(), vault.env), []string{"agent", "next-id", "--vault", vault.name, "--type", "Spec"})
			require.ErrorIs(t, err, silentExitError{code: 1})
			require.Empty(t, stdout)
			var payload map[string]any
			require.NoError(t, json.Unmarshal([]byte(stderr), &payload))
			require.Equal(t, map[string]any{"error": tc.message}, payload)
		})
	}
}

func TestAgentIdentifiersRefreshNotesWithoutIndexingCode(t *testing.T) {
	for _, command := range []string{"next-id", "ontology-authoring-guide"} {
		t.Run(command, func(t *testing.T) {
			files := nextIDFixtureFiles()
			files[".rhizome/config.yml"] = "notes: {}\ncode:\n  enabled: true\n"
			files["src/unrelated.go"] = "package unrelated\nfunc Example() {}\n"
			vault := setupAgentTestVault(t, files)
			db := filepath.Join(vault.path, ".rhizome", "db.sqlite")
			require.NoError(t, os.Remove(db))
			ctx := vaultconfig.WithEnv(t.Context(), vault.env)
			check := func(want string) {
				t.Helper()
				stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", command, "--vault", vault.name, "--type", "Spec"})
				require.NoError(t, err, stderr)
				require.Empty(t, stderr)
				if command == "next-id" {
					var result idalloc.Result
					require.NoError(t, json.Unmarshal([]byte(stdout), &result))
					require.Equal(t, want, result.Next)
				} else {
					require.Contains(t, stdout, "next available id: `"+want+"`")
				}
			}
			check("SPEC-0008")
			path := filepath.Join(vault.path, "specs", "third.md")
			require.NoError(t, os.WriteFile(path, []byte("---\nid: SPEC-0012\nsummary: third\n---\n"), 0o644))
			check("SPEC-0013")
			require.NoError(t, os.WriteFile(path, []byte("---\nid: SPEC-0015\nsummary: third\n---\n"), 0o644))
			check("SPEC-0016")
			require.NoError(t, os.Remove(path))
			check("SPEC-0008")

			store, err := semdb.Open(db)
			require.NoError(t, err)
			defer store.Close()
			indexed, err := store.IndexedFilePaths(ctx)
			require.NoError(t, err)
			require.Empty(t, indexed)
		})
	}
}

func TestAgentIdentifiersRefreshPublishedAnchors(t *testing.T) {
	for _, command := range []string{"next-id", "ontology-authoring-guide"} {
		t.Run(command, func(t *testing.T) {
			note := func(target string) string {
				return "---\nid: SPEC-0001\nsummary: demo\ncode-anchors:\n  any:\n    - label: DemoLink\n      ref: glob:" + target + "\n---\n"
			}
			vault := setupAgentTestVault(t, map[string]string{
				".rhizome/ontology/schema.graphql": nextIDSchemaSDL,
				".rhizome/config.yml":              "notes: {}\ncode:\n  enabled: true\n",
				"src/old.go":                       "package demo\nfunc Alpha() {}\n",
				"src/new.go":                       "package demo\nfunc Beta() {}\n",
				"specs/demo.md":                    note("src/old.go"),
			})
			ctx := vaultconfig.WithEnv(t.Context(), vault.env)
			_, stderr, err := runRootCLI(t, ctx, []string{"index", "--in-process", "--vault", vault.name})
			require.NoError(t, err, stderr)
			fileContext := func(path string) string {
				t.Helper()
				stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "file-context", "--vault", vault.name, "--file", path, "--intent", "probe"})
				require.NoError(t, err, stderr)
				var result agentapi.ContextTextResponse
				require.NoError(t, json.Unmarshal([]byte(stdout), &result))
				require.NotNil(t, result.IndexedEnrichment)
				require.Equal(t, "available", string(result.IndexedEnrichment.Status))
				return result.Text
			}
			const link = `source="anchor:DemoLink"`
			require.Contains(t, fileContext("src/old.go"), link)
			require.NoError(t, os.WriteFile(filepath.Join(vault.path, "specs/demo.md"), []byte(note("src/new.go")), 0o644))
			stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", command, "--vault", vault.name, "--type", "Spec"})
			require.NoError(t, err, stderr)
			require.Contains(t, stdout, "SPEC-0002")
			require.NotContains(t, fileContext("src/old.go"), link)
			require.Contains(t, fileContext("src/new.go"), link)
		})
	}
}

func TestAgentNextIDBeforeFirstNote(t *testing.T) {
	vault := setupAgentTestVault(t, map[string]string{".rhizome/ontology/schema.graphql": nextIDSchemaSDL})
	stdout, stderr, err := runRootCLI(t, vaultconfig.WithEnv(t.Context(), vault.env), []string{"agent", "next-id", "--vault", vault.name, "--type", "Spec"})
	require.NoError(t, err, stderr)
	var result idalloc.Result
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	require.Equal(t, "SPEC-0001", result.Next)
}

func TestAgentNextIDRespectsConfiguredNoteOwnership(t *testing.T) {
	files := nextIDFixtureFiles()
	files[".rhizome/config.yml"] = "notes:\n  includes: [\"specs/**\"]\n  excludes: [\"specs/beta.md\"]\n"
	files["specs/unclaimed.json"] = `{"id":"SPEC-0100"}`
	vault := setupAgentTestVault(t, files)
	ctx := vaultconfig.WithEnv(t.Context(), vault.env)
	stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "next-id", "--vault", vault.name, "--type", "Spec"})
	require.NoError(t, err, stderr)
	var result idalloc.Result
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	require.Equal(t, "SPEC-0002", result.Next)

	store, err := semdb.Open(filepath.Join(vault.path, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer store.Close()
	notes, err := store.CurrentNoteMetadataPaths(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"specs/alpha.md"}, notes)
}

func TestAgentNextIDRequiresCurrentOwnerAndReadyPublication(t *testing.T) {
	executable, err := os.Executable()
	require.NoError(t, err)
	build := appruntime.BuildID(version.Version, executable)
	for _, tc := range []struct {
		name, ownerBuild   string
		current, published bool
	}{
		{"current", build, true, true},
		{"missing publication", build, true, false},
		{"pending", build, false, true},
		{"other build", "another-build", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := setupAgentTestVault(t, nextIDFixtureFiles())
			if tc.published {
				indexOntologyTestVault(t, vault.path)
			}
			attachFakeRuntimeBuild(t, vault.path, tc.ownerBuild, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != appruntime.ProjectionSyncPath {
					t.Errorf("unexpected request to %s", r.URL.Path)
				}
				_ = json.NewEncoder(w).Encode(appruntime.ProjectionSyncResponse{Current: tc.current})
			})
			want := "SPEC-0008"
			if tc.current && tc.published && tc.ownerBuild == build {
				// The reader can use the owner's publication while the writer holds its lease.
				lease, acquired, err := indexlock.TryAcquireLease(vault.path, indexlock.AcquireOptions{})
				require.NoError(t, err)
				require.True(t, acquired)
				defer lease.Release()
			} else {
				require.NoError(t, os.Remove(filepath.Join(vault.path, "specs/beta.md")))
				want = "SPEC-0002"
			}
			ctx, cancel := context.WithTimeout(vaultconfig.WithEnv(t.Context(), vault.env), 5*time.Second)
			defer cancel()
			stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "next-id", "--vault", vault.name, "--type", "Spec"})
			require.NoError(t, err, stderr)
			var result idalloc.Result
			require.NoError(t, json.Unmarshal([]byte(stdout), &result))
			require.Equal(t, want, result.Next)
		})
	}
}

func TestAgentNextIDCancellationPreservesIndexWriter(t *testing.T) {
	vault := setupAgentTestVault(t, nextIDFixtureFiles())
	indexOntologyTestVault(t, vault.path)
	require.NoError(t, os.Remove(filepath.Join(vault.path, "specs/beta.md")))
	lease, acquired, err := indexlock.TryAcquireLease(vault.path, indexlock.AcquireOptions{})
	require.NoError(t, err)
	require.True(t, acquired)
	defer lease.Release()

	opts := newRuntimeOptionsForTest(t)
	opts.vaultName = vault.name
	ctx, cancel := context.WithTimeout(vaultconfig.WithEnv(t.Context(), vault.env), 100*time.Millisecond)
	defer cancel()
	result, err := opts.allocateAgentNextID(ctx, "Spec", 1, nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, result)
	require.NoError(t, lease.Validate(vault.path))
}

func TestAgentIdentifiersRespectPublisherPruning(t *testing.T) {
	vault := setupAgentTestVault(t, map[string]string{
		".rhizome/ontology/schema.graphql": `type Spec @node(paths: ["**/*.md"]) { id: String! @field @identifier(preferred: true, prefix: "SPEC") }`,
		".rhizome/ignore":                  "scratch/\n",
		"spec.md":                          "---\nid: SPEC-0001\n---\n",
		"vendor/spec.md":                   "---\nid: SPEC-0099\n---\n",
	})
	ctx := vaultconfig.WithEnv(t.Context(), vault.env)
	stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "next-id", "--vault", vault.name, "--type", "Spec"})
	require.NoError(t, err, stderr)
	var result idalloc.Result
	require.NoError(t, json.Unmarshal([]byte(stdout), &result))
	require.Equal(t, "SPEC-0002", result.Next)
	require.Equal(t, 1, result.OwnersScanned)
}

func TestAgentIdentifiersKeepOnlyIndexedContextBelowExcludes(t *testing.T) {
	vault := setupAgentTestVault(t, map[string]string{
		".rhizome/ontology/schema.graphql": `type Spec @node(paths: ["**/*.md"]) { id: String! @field @identifier(preferred: true, prefix: "SPEC") }`,
		".rhizome/config.yml":              "notes:\n  excludes: [private]\n",
		"private/CONTEXT.md":               "---\nid: SPEC-0007\n---\n",
	})
	indexOntologyTestVault(t, vault.path)
	dir := filepath.Join(vault.path, "private", "new")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "CONTEXT.md"), []byte("---\nid: SPEC-0099\n---\n"), 0o644))
	ctx := vaultconfig.WithEnv(t.Context(), vault.env)
	stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "ontology-authoring-guide", "--vault", vault.name, "--type", "Spec"})
	require.NoError(t, err, stderr)
	require.Contains(t, stdout, "next available id: `SPEC-0008`")
}
