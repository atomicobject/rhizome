package indexing

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

// The old projector accepted malformed frontmatter silently. The new one
// emits the built-in diagnostic and rejects one previously valid source.
type upgradeMarkdown struct {
	markdown.Provider
	old bool
}

func (p upgradeMarkdown) Descriptor() noteformat.Descriptor {
	d := p.Provider.Descriptor()
	if p.old {
		d.ProjectionVersion = d.ProjectionVersion + "-prev"
	}
	return d
}

func (p upgradeMarkdown) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	d := p.Descriptor()
	if !p.old && source.Path() == "notes/rejected.md" {
		return noteformat.NewProjectionWithFacts(d.ProviderVersion, d.ProjectionVersion, noteformat.ProjectionStatusFatal, []noteformat.Diagnostic{{Code: "test_rejected", Message: "rejected by upgraded parser", Category: noteformat.DiagnosticCategorySource, Blocking: true, AffectedOperation: noteformat.DiagnosticOperationProjection}}, d.Capabilities, noteformat.ProjectionFacts{})
	}
	projection, err := p.Provider.Project(source)
	if p.old {
		projection.ProjectionVersion = d.ProjectionVersion
		projection.Diagnostics = nil
	}
	return projection, err
}

func runUpgradeIndex(t *testing.T, root string, old bool) indexingperf.Snapshot {
	t.Helper()
	p := upgradeMarkdown{old: old}
	registry, err := noteformat.NewRegistry(p)
	require.NoError(t, err)
	runtime, err := noteformat.NewRuntime(registry, p)
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(runtime)
	require.NoError(t, err)
	def, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	c := indexingperf.New()
	require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(t.Context(), c), UnifiedOptions{VaultPath: root, VaultDef: def, NoteMetadata: indexer, SkipConfigPersistence: true}))
	return c.Snapshot()
}

func upgradeWork(s indexingperf.Snapshot) map[string]int64 {
	work := map[string]int64{}
	for _, w := range s.DBWrites {
		work[w.Op] += w.Count
	}
	for _, span := range s.Spans {
		work[span.Name] += span.Count
	}
	for _, latency := range s.Latencies {
		if latency.Name == string(indexingperf.ProcessNote) {
			work[latency.Name] += latency.Count
		}
	}
	for _, counter := range s.Counters {
		work[counter.Name] += counter.Total
	}
	return work
}

func TestUnifiedProjectionUpgradeReusesUnchangedBodies(t *testing.T) {
	root := t.TempDir()
	writeUpgradeWorkload(t, root)
	initial := upgradeWork(runUpgradeIndex(t, root, true))
	require.EqualValues(t, 12, initial[string(indexingperf.ProcessNote)])
	require.Positive(t, initial["intel.upsert_embeddings"])
	require.Positive(t, initial[string(indexingperf.ProviderCalls)])
	store := openTouchParityStore(t, root)
	_, err := store.DB().Exec("UPDATE ontology_schema_state SET materialization_version=?", ontology.OntologyMaterializationVersion-1)
	require.NoError(t, err)
	work := upgradeWork(runUpgradeIndex(t, root, false))
	t.Logf("catalog writes %d, body passes %d + %d final, embedding writes %d, provider calls %d", work["intel.apply_ontology_delta"], work["sync_ontology_body"], work["sync_ontology_body_final"], work["intel.upsert_embeddings"], work[string(indexingperf.ProviderCalls)])
	require.EqualValues(t, 1, work["intel.apply_ownership_transition"])
	require.Zero(t, work[string(indexingperf.ProcessNote)])
	require.Equal(t, int64(1), work["intel.apply_ontology_delta"])
	require.Equal(t, int64(1), work["sync_ontology_body"])
	require.Zero(t, work["sync_ontology_body_final"])
	require.Zero(t, work["intel.upsert_embeddings"])
	require.Zero(t, work[string(indexingperf.ProviderCalls)])
	fresh := t.TempDir()
	writeUpgradeWorkload(t, fresh)
	runUpgradeIndex(t, fresh, false)
	requireUpgradeParity(t, root, fresh)
	noop := upgradeWork(runUpgradeIndex(t, root, false))
	for _, op := range []string{"intel.apply_ownership_transition", "intel.apply_ontology_delta", "ingest_notes", "sync_ontology_body", "sync_ontology_body_final", "intel.upsert_embeddings", string(indexingperf.ProviderCalls)} {
		require.Zero(t, noop[op], op)
	}
}

func writeUpgradeWorkload(t *testing.T, root string) {
	writeIndexingParityWorkload(t, root, 12, 1)
	anchored := strings.Replace(indexingParityNote(0, 12, "Initial"), "type: Project", "type: Project\ntitle: Authored title\naliases: [First]\ncode-anchors:\n  go:\n    - label: first-anchor\n      glob: src/**/*.go", 1)
	writeTouchParityNote(t, root, "notes/project-0000.md", anchored)
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/unit_0000.go"), []byte("package workload\n// Unit0 follows [[project-0000]].\nfunc Unit0(value int) int { return value }\n"), 0600))
	writeTouchParityNote(t, root, "notes/project-0001.md", "---\ntitle: [unterminated\n---\n# Body title\n#inline\nSee [[project-0000]].\n")
}

func changeUpgradeWorkload(t *testing.T, root string) {
	writeTouchParityNote(t, root, "notes/project-0002.md", indexingParityNote(2, 12, "Changed"))
	require.NoError(t, os.Remove(filepath.Join(root, "notes/project-0004.md")))
	writeTouchParityNote(t, root, "notes/new.md", "# Added\n\n[Project](project-0000.md)\n")
}

func upgradeSnapshot(t *testing.T, root string) map[string][]string {
	t.Helper()
	store := openTouchParityStore(t, root)
	ctx := t.Context()
	result, err := canonicalWorkloadSnapshot(t, ctx, store, root)
	require.NoError(t, err)
	rows, err := workloadRows(ctx, store, root, map[string]string{
		"payloads":     "SELECT n.path, p.payload_json FROM note_projection_payloads p JOIN notes n ON n.id=p.note_id",
		"link-inputs":  "SELECT n.path, i.lookup_key FROM note_link_inputs i JOIN notes n ON n.id=i.note_id",
		"projections":  "SELECT n.path, n.indexer_version, p.provider_version, p.projection_version, p.source_content_hash, p.status, p.diagnostic_code, p.diagnostic_detail FROM notes n JOIN note_projection_state p ON p.note_id=n.id",
		"diagnostics":  "SELECT n.path, d.ordinal, d.code, d.category, d.message, d.range_present, d.start_byte, d.end_byte, d.blocking, d.affected_operation FROM note_projection_diagnostics d JOIN notes n ON n.id=d.note_id",
		"metadata":     "SELECT n.path, k.property_name, p.source, p.value_text, p.value_norm, p.value_kind, p.is_list, p.list_ordinal FROM note_property_values p JOIN notes n ON n.id=p.note_id JOIN property_keys k ON k.property_id=p.property_id",
		"tags":         "SELECT n.path, t.tag_norm FROM note_tags t JOIN notes n ON n.id=t.note_id",
		"fragments":    "SELECT n.path, t.target_kind, t.target_text, t.target_norm, t.ordinal FROM note_fragment_targets t JOIN notes n ON n.id=t.note_id",
		"regions":      "SELECT n.path, r.ordinal, r.origin, r.region_kind, r.region_text, r.media_type, r.range_present, r.start_byte, r.end_byte FROM note_search_regions r JOIN notes n ON n.id=r.note_id",
		"note-anchors": "SELECT n.path, a.label, a.kind, a.lang, g.pattern FROM note_anchors na JOIN anchors a ON a.id=na.anchor_id JOIN notes n ON n.id=na.note_id LEFT JOIN anchor_globs g ON g.anchor_id=a.id",
		"embeddings":   "SELECT chunk_id, norm, dimensions FROM intel_embeddings",
	})
	require.NoError(t, err)
	maps.Copy(result, rows)
	state, err := store.GetOntologySchemaState(ctx)
	require.NoError(t, err)
	require.EqualValues(t, ontology.OntologyMaterializationVersion, state.MaterializationVersion)
	require.True(t, state.Ready)
	debt, err := workloadDerivedDebt(ctx, store)
	require.NoError(t, err)
	require.Zero(t, debt)
	return result
}

func requireUpgradeParity(t *testing.T, root, fresh string) {
	t.Helper()
	want, got := upgradeSnapshot(t, fresh), upgradeSnapshot(t, root)
	for _, key := range []string{"diagnostics", "projections", "note-anchors", "doc-sections", "links", "doc-links", "ontology-edges", "nodes", "vectors", "embeddings"} {
		require.NotEmpty(t, want[key], key)
	}
	for key, rows := range want {
		require.Equal(t, rows, got[key], key)
	}
}

func TestUnifiedProjectionUpgradeMixedBatchMatchesCleanRebuild(t *testing.T) {
	root, fresh := t.TempDir(), t.TempDir()
	writeUpgradeWorkload(t, root)
	writeUpgradeWorkload(t, fresh)
	runUpgradeIndex(t, root, true)
	store := openTouchParityStore(t, root)
	_, err := store.DB().Exec("UPDATE ontology_schema_state SET materialization_version=?; UPDATE notes SET indexer_version='' WHERE path='notes/project-0005.md'; UPDATE notes SET indexer_version='old' WHERE path='notes/project-0006.md'", ontology.OntologyMaterializationVersion-1)
	require.NoError(t, err)
	for _, path := range []string{root, fresh} {
		changeUpgradeWorkload(t, path)
		work := upgradeWork(runUpgradeIndex(t, path, false))
		if path == root {
			// Includes one unchanged note that links to a changed one.
			require.EqualValues(t, 5, work[string(indexingperf.ProcessNote)])
		}
	}
	requireUpgradeParity(t, root, fresh)
}

func TestUnifiedProjectionUpgradeRetiresFatalNote(t *testing.T) {
	root := t.TempDir()
	writeUpgradeWorkload(t, root)
	const rejected = "notes/rejected.md"
	writeTouchParityNote(t, root, rejected, "---\ntype: Project\nname: Rejected\ncode-anchors:\n  go:\n    - label: rejected-anchor\n      glob: src/**/*.go\n---\n# Rejected\nSee [[project-0000]].\n")
	runUpgradeIndex(t, root, true)
	store := openTouchParityStore(t, root)
	count := func(query string) int {
		t.Helper()
		var n int
		require.NoError(t, store.DB().QueryRow("SELECT count(*) FROM "+query, rejected).Scan(&n))
		return n
	}
	tables := []string{
		"intel_doc_sections WHERE path=?",
		"note_anchors a JOIN notes n ON n.id=a.note_id WHERE n.path=?",
		"graph_doc_edges WHERE src_path=?",
		"ontology_nodes WHERE note_path=?",
		"ontology_node_embedding_state WHERE note_path=?",
	}
	for _, query := range tables {
		require.Positive(t, count(query), query)
	}
	var chunk string
	require.NoError(t, store.DB().QueryRow("SELECT chunk_id FROM ontology_node_embedding_state WHERE note_path=?", rejected).Scan(&chunk))
	runUpgradeIndex(t, root, false)
	for _, query := range tables {
		require.Zero(t, count(query), query)
	}
	for _, table := range []string{"intel_chunks", "intel_embeddings"} {
		var n int
		require.NoError(t, store.DB().QueryRow("SELECT count(*) FROM "+table+" WHERE chunk_id=?", chunk).Scan(&n))
		require.Zero(t, n, table)
	}
	facts, err := store.DurableNoteFactsByPaths(t.Context(), []string{rejected})
	require.NoError(t, err)
	projection := facts.MetadataRows[rejected].Projection
	require.Equal(t, semdb.NoteProjectionStatusFatal, projection.Status)
	require.Equal(t, markdown.Provider{}.Descriptor().ProjectionVersion, projection.ProjectionVersion)
	require.Equal(t, "test_rejected", projection.DiagnosticCode)
	require.Len(t, facts.ProjectionDiagnostics, 1)
	require.Equal(t, projection.DiagnosticCode, facts.ProjectionDiagnostics[0].Code)
	require.True(t, facts.ProjectionDiagnostics[0].Blocking)
}
