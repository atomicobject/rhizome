package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/validationproduct"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/testutil/indexingworkload"
	"github.com/stretchr/testify/require"
)

func TestLiveSaveThenRestartReembedsWithoutFileEvent(t *testing.T) {
	t.Parallel()
	rt, w, provider := liveWorkloadWatcher(t)
	w.derived.close()
	path := "notes/project-0000.md"
	var oldHash string
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT chunk_text_hash FROM ontology_node_embedding_state WHERE note_path=?`, path).Scan(&oldHash))
	calls := provider.calls.Load()
	require.NoError(t, os.WriteFile(filepath.Join(rt.VaultPath, path), []byte(indexingworkload.Note(0, 16, "Saved before restart")), 0o600))
	saved, err := validationproduct.RefreshValidationProjection(t.Context(), validationproduct.ValidationProjectionRequest{
		Lane: w.lane, VaultPath: rt.VaultPath, VaultDef: w.vaultDef,
		NoteMetadata: w.noteMetadataIndexer, Target: validationproduct.ValidationProjectionLive,
		ExactPaths: &validationproduct.ValidationProjectionPaths{Changed: []paths.NotePath{paths.NotePath(path)}},
	})
	require.NoError(t, err)
	require.NoError(t, saved.Close())
	require.Equal(t, calls, provider.calls.Load(), "save only publishes structural projection")
	debt, err := rt.IntelStore().PendingDerivedWork(t.Context(), time.Now().Add(time.Minute), 32)
	require.NoError(t, err)
	var sawPathOntology bool
	for _, d := range debt {
		if d.Kind == codeanchor.DerivedOntology && d.Path == path && d.Ready {
			sawPathOntology = true
		}
	}
	require.True(t, sawPathOntology, "live projection mutation must record a ready path-scoped ontology derived ticket")
	var savedHash string
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT chunk_text_hash FROM ontology_node_embedding_state WHERE note_path=?`, path).Scan(&savedHash))
	require.Equal(t, oldHash, savedHash, "save retains the previous embedding until indexing")
	root := rt.VaultPath
	w.lane.Close()
	require.NoError(t, rt.Close())

	// Restart the runtime with real leader startup and the deterministic provider.
	// WatchHub stays disabled, so only the restart pass can discover this save.
	restarted, err := NewLiveRuntime(t.Context(), LiveOptions{VaultName: root, DisableWatchHub: true, DisableSessionStore: true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restarted.Close()) })
	require.NoError(t, restarted.WaitForCodeIndex(t.Context()))
	require.Eventually(t, func() bool {
		var current int
		err := restarted.IntelStore().DB().QueryRowContext(t.Context(), `SELECT count(*) FROM ontology_node_embedding_state s JOIN ontology_nodes n ON n.node_id=s.node_id JOIN intel_embeddings e ON e.chunk_id=s.chunk_id JOIN intel_chunks c ON c.chunk_id=e.chunk_id JOIN intel_embeddings_vec_d8 v ON v.chunk_id=c.id WHERE s.note_path=? AND s.node_structure_fingerprint=n.structural_fingerprint AND s.chunk_text_hash != ?`, path, oldHash).Scan(&current)
		return err == nil && current > 0
	}, 30*time.Second, 10*time.Millisecond, "restart must publish a vector for the saved content without a file event")
}

func TestCLIValidationProjectionRecordsDerivedDebtAndEmbedsNewHTMLAndYAMLOnRestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	writeFile(".rhizome/config.yml", `notes:
  includes: ["notes/*.md", "docs/*.html", "model/*.yaml"]
  links: both
code:
  enabled: false
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 8
  maxConcurrency: 4
`)
	writeFile(".rhizome/ontology/schema.graphql", `
type NoteDoc @node(paths: ["notes/*.md"]) {
  title: String
}
type Page @node(paths: ["docs/*.html"]) {
  title: String
}
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/services.yaml"], select: "services", key: {field: "id"}, title: ["name", "$key"], space: "selected", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
}
`)
	writeFile("notes/seed.md", "# Seed\nInitial note.\n")
	writeFile("model/services.yaml", "services:\n  - id: svc-a\n    name: Alpha Initial\n")

	// 1. Initial boot indexes and embeds the seed vault.
	rt, err := NewLiveRuntime(t.Context(), LiveOptions{VaultName: root, DisableWatchHub: true, DisableSessionStore: true})
	require.NoError(t, err)
	require.NoError(t, rt.WaitForCodeIndex(t.Context()))
	require.Eventually(t, func() bool {
		var embedded, pending int
		_ = rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT count(DISTINCT note_path) FROM ontology_node_embedding_state`).Scan(&embedded)
		_ = rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT count(*) FROM derived_work`).Scan(&pending)
		return embedded == 2 && pending == 0
	}, 30*time.Second, 20*time.Millisecond, "initial boot must embed seed note and YAML record")

	var oldYAMLHash string
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT chunk_text_hash FROM ontology_node_embedding_state WHERE note_path='model/services.yaml'`).Scan(&oldYAMLHash))
	vaultDef := rt.VaultDef
	noteMeta := rt.noteMetadataIndexer
	// Shut down serve completely so projection runs CLI-style with serve down.
	require.NoError(t, rt.Close())

	// 2. While serve is down, add a brand-new HTML note (no embedding state row)
	// and edit a keyed YAML record field (same key svc-a, unchanged structural_fingerprint),
	// then run CLI-style live validation projection (Lane == nil, ExactPaths == nil).
	writeFile("docs/added.html", "<!doctype html><title>Added Page</title><p>Fresh HTML body</p>")
	writeFile("model/services.yaml", "services:\n  - id: svc-a\n    name: Alpha Updated Offline\n")
	proj, err := validationproduct.RefreshValidationProjection(t.Context(), validationproduct.ValidationProjectionRequest{
		VaultPath:    root,
		VaultDef:     vaultDef,
		NoteMetadata: noteMeta,
		Target:       validationproduct.ValidationProjectionLive,
	})
	require.NoError(t, err)

	// Verify durable path-scoped ready derived tickets were recorded while serve was down.
	debt, err := proj.Runtime.Store.PendingDerivedWork(t.Context(), time.Now().Add(time.Minute), 32)
	require.NoError(t, err)
	var sawHTML, sawYAML, sawGlobalOntology bool
	for _, d := range debt {
		if d.Kind == codeanchor.DerivedOntology && d.Path == "docs/added.html" && d.Ready {
			sawHTML = true
		}
		if d.Kind == codeanchor.DerivedOntology && d.Path == "model/services.yaml" && d.Ready {
			sawYAML = true
		}
		if d.Kind == codeanchor.DerivedOntology && d.Path == "" {
			sawGlobalOntology = true
		}
	}
	require.True(t, sawHTML, "CLI live projection must record ready path-scoped ontology ticket for new HTML note")
	require.True(t, sawYAML, "CLI live projection must record ready path-scoped ontology ticket for edited YAML record")
	require.False(t, sawGlobalOntology, "path-scoped CLI live projection must not create a global ontology ticket")
	require.NoError(t, proj.Close())

	// 3. Restart serve with WatchHub disabled (no file events) and fake provider.
	// Both the new HTML node and the edited YAML record must be embedded.
	restarted, err := NewLiveRuntime(t.Context(), LiveOptions{VaultName: root, DisableWatchHub: true, DisableSessionStore: true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restarted.Close()) })
	require.NoError(t, restarted.WaitForCodeIndex(t.Context()))
	require.Eventually(t, func() bool {
		var htmlVecs, yamlVecs, pending int
		err1 := restarted.IntelStore().DB().QueryRowContext(t.Context(), `
			SELECT count(*)
			FROM ontology_node_embedding_state s
			JOIN ontology_nodes n ON n.node_id = s.node_id
			JOIN intel_embeddings e ON e.chunk_id = s.chunk_id
			JOIN intel_chunks c ON c.chunk_id = e.chunk_id
			JOIN intel_embeddings_vec_d8 v ON v.chunk_id = c.id
			WHERE s.note_path = 'docs/added.html' AND s.node_structure_fingerprint = n.structural_fingerprint
		`).Scan(&htmlVecs)
		err2 := restarted.IntelStore().DB().QueryRowContext(t.Context(), `
			SELECT count(*)
			FROM ontology_node_embedding_state s
			JOIN ontology_nodes n ON n.node_id = s.node_id
			JOIN intel_embeddings e ON e.chunk_id = s.chunk_id
			JOIN intel_chunks c ON c.chunk_id = e.chunk_id
			JOIN intel_embeddings_vec_d8 v ON v.chunk_id = c.id
			WHERE s.note_path = 'model/services.yaml' AND s.chunk_text_hash != ?
		`, oldYAMLHash).Scan(&yamlVecs)
		err3 := restarted.IntelStore().DB().QueryRowContext(t.Context(), `SELECT count(*) FROM derived_work`).Scan(&pending)
		return err1 == nil && err2 == nil && err3 == nil && htmlVecs > 0 && yamlVecs > 0 && pending == 0
	}, 30*time.Second, 20*time.Millisecond, "restart must embed new HTML node and re-embed edited YAML record without file events")
}
