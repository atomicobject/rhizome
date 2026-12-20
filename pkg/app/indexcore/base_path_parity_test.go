package indexcore_test

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/html"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestCopiedIndexAtNewPathHasIdenticalMetadataAndOntologyRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootA := filepath.Join(t.TempDir(), "vault-alpha")
	rootBRebuild := filepath.Join(t.TempDir(), "nested", "worktree-beta-rebuild")
	rootBCopied := filepath.Join(t.TempDir(), "nested", "worktree-beta-copied")

	files := map[string]string{
		".rhizome/ontology/schema.graphql": `
type Project @node(paths: ["notes/projects/*.md"]) @traversal(intents: ["docs_for_code"], includeAmbient: true) {
  name: String!
  status: String
  peer: Project @link
  milestones: MilestonesSection @contains(level: H2, heading: "Milestones")
}

type MilestonesSection implements Section {
  items: [Milestone!] @contains(level: H3)
}

type Milestone implements Section @node(locator: EMBEDDED) {
  owner: Project @link
}
`,
		"notes/projects/alpha.md": `---
type: Project
name: Alpha
status: active
aliases: [Alpha Project, AP-1]
tags: [Roadmap, Core]
peer: "[[beta]]"
meta:
  nested: [1, true, null]
---
# Alpha

priority:: high
See [[Beta Project]] and [Beta](beta.md) and [[untyped#Details]].

## Milestones

### Ship v1

owner:: [[beta]]
Deliver initial milestone.
^m-v1
`,
		"notes/projects/beta.md": `---
type: Project
name: Beta
status: planned
aliases: [Beta Project]
peer: "[[AP-1]]"
---
# Beta

Back reference to [[Alpha Project#Milestones]] and [[alpha#^m-v1]].
`,
		"notes/untyped.md": `---
tags: [Reference]
---
# Untyped Reference

## Details
Some reference notes linking to [[alpha]] and [[missing-target]].
`,
		"notes/malformed.md": `---
broken: [unterminated
---
# Malformed Frontmatter
`,
		"docs/report.html": `<!doctype html><title>Status Report</title><p>HTML note with <a href="../notes/untyped.md">link</a>.</p>`,
	}
	for rel, content := range files {
		abs := filepath.Join(rootA, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}

	vaultDefFor := func(root string) obsidian.VaultDefinition {
		return obsidian.VaultDefinition{
			Root:     root,
			Includes: []string{"notes/**/*.md", "docs/*.html"},
			Excludes: []string{"private/**"},
			Links:    obsidian.LinkTypeBoth,
		}
	}
	newIndexer := func(t *testing.T) notemeta.Indexer {
		t.Helper()
		registry, err := noteformat.NewRegistry(markdown.New(), html.New())
		require.NoError(t, err)
		rt, err := noteformat.NewRuntime(registry, markdown.New(), html.New())
		require.NoError(t, err)
		indexer, err := notemeta.NewIndexer(rt)
		require.NoError(t, err)
		return indexer
	}
	publishVault := func(t *testing.T, root string, force bool) (*sqlite.Store, func(), indexcore.Result) {
		t.Helper()
		lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/base-path-parity"})
		require.NoError(t, err)
		require.True(t, acquired)
		defer func() { require.NoError(t, lease.Release()) }()
		cfg := anchors.DefaultConfig(root)
		store, cleanup, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadWrite, Config: &cfg, Create: true})
		require.NoError(t, err)
		svc, _ := codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
			VaultPath: root, CodeCfg: cfg, Store: store, IncludeIndexers: true, WriteAccess: true,
		})
		writer := indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, svc, store))
		req := indexcore.Request{
			VaultDefinition: vaultDefFor(root),
			CodeConfig:      cfg,
			NoteMetadata:    newIndexer(t),
			ForceMetadata:   force,
			ForceOntology:   force,
		}
		discovery, err := indexcore.Discover(ctx, req, store)
		require.NoError(t, err)
		result, err := indexcore.Publish(ctx, lease, req, discovery, svc, store, writer, indexcore.PublishOptions{})
		require.NoError(t, err)
		require.NoError(t, writer.FlushAndWait(ctx))
		require.NoError(t, writer.Close())
		return store, cleanup, result
	}

	storeA, cleanupA, initialA := publishVault(t, rootA, false)
	for _, ticket := range initialA.DerivedWork {
		require.NoError(t, storeA.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	rowsA := dumpPersistedNoteAndOntologyRows(t, ctx, storeA.DB())
	stateA, err := storeA.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.True(t, stateA.Ready)
	_, err = storeA.DB().ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	require.NoError(t, err)
	cleanupA()

	for _, table := range []string{
		"notes",
		"note_projection_state",
		"note_projection_payloads",
		"note_property_values",
		"note_tags",
		"note_search_terms",
		"note_fragment_targets",
		"note_search_regions",
		"note_link_inputs",
		"graph_doc_edges",
		"ontology_nodes",
		"ontology_node_field_values",
		"ontology_node_field_value_dependencies",
		"ontology_note_types",
		"ontology_note_state",
		"ontology_note_assessments",
		"ontology_edges",
		"ontology_type_policies",
		"ontology_schema_state",
	} {
		require.NotEmpty(t, rowsA[table], "fixture should populate %s", table)
	}

	// 1. Copy vault source files ONLY (no .rhizome/db.sqlite) from A to B1 and
	// build the index from empty at path B1; every persisted note metadata and
	// ontology table must be identical to path A.
	copyVaultTree(t, rootA, rootBRebuild, false)
	_, dbStatErr := os.Stat(filepath.Join(rootBRebuild, ".rhizome", "db.sqlite"))
	require.ErrorIs(t, dbStatErr, os.ErrNotExist, "fresh rebuild comparison destination must start from an empty database")
	storeBRebuild, cleanupBRebuild, _ := publishVault(t, rootBRebuild, false)
	rowsB := dumpPersistedNoteAndOntologyRows(t, ctx, storeBRebuild.DB())
	stateBRebuild, err := storeBRebuild.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	cleanupBRebuild()

	for table, want := range rowsA {
		require.Equal(t, want, rowsB[table], "persisted table %s must be identical across vault base paths", table)
	}
	require.Equal(t, stateA.NotesHash, stateBRebuild.NotesHash, "note metadata state hash must match across vault base paths")

	// 2. Copy vault + .rhizome/db.sqlite from A to B2 without forcing a rebuild;
	// copied index must have zero dirty paths, no EnsureIndexed rebuild, zero
	// projections on hash-first full publish, and no bootstrap delta when a
	// single note is edited.
	copyVaultTree(t, rootA, rootBCopied, true)
	_, cleanupBCopiedPublish, copiedResult := publishVault(t, rootBCopied, false)
	require.Empty(t, copiedResult.Notes.ChangedPaths, "copied index at new base path must not rebuild notes on full publish")
	require.Empty(t, copiedResult.DerivedWork, "copied index at new base path must schedule zero derived tickets")
	cleanupBCopiedPublish()

	cfgB := anchors.DefaultConfig(rootBCopied)
	storeBCopied, cleanupBCopied, err := indexstore.Open(rootBCopied, indexstore.Options{Access: indexstore.ReadWrite, Config: &cfgB})
	require.NoError(t, err)
	defer cleanupBCopied()

	indexerB := newIndexer(t)
	vaultDefB := vaultDefFor(rootBCopied)
	dirty, err := indexerB.DiscoverDirtyPaths(ctx, vaultDefB, &obsidian.Note{}, storeBCopied)
	require.NoError(t, err)
	require.Empty(t, dirty.Changed, "copied index at new base path must report zero changed notes")
	require.Empty(t, dirty.Deleted, "copied index at new base path must report zero deleted notes")
	require.Equal(t, stateA.NotesHash, dirty.NotesHash)

	ensured, err := indexerB.EnsureIndexed(ctx, vaultDefB, &obsidian.Note{}, storeBCopied)
	require.NoError(t, err)
	require.False(t, ensured.Dirty, "EnsureIndexed must treat copied index at new base path as clean")

	// Editing one note at B2 must produce a path-scoped delta (not a full bootstrap delta).
	editedPath := filepath.Join(rootBCopied, "notes", "untyped.md")
	require.NoError(t, os.WriteFile(editedPath, []byte("---\ntags: [Reference]\n---\n# Untyped Reference\n\nUpdated body linking to [[alpha]].\n"), 0o600))
	delta, err := indexerB.BuildPathDelta(ctx, vaultDefB, &obsidian.Note{}, storeBCopied, []string{"notes/untyped.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, delta)
	require.Len(t, delta.Notes, 1, "copied index must not fall back to a full bootstrap delta")
	require.Equal(t, "notes/untyped.md", delta.Notes[0].Path)
	require.Empty(t, delta.DeletedPaths)
}

func copyVaultTree(t *testing.T, srcRoot, dstRoot string, copyDB bool) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dstRoot, 0o755)
		}
		base := filepath.Base(rel)
		if filepath.Ext(base) == ".lock" || filepath.Ext(base) == ".sqlite-wal" || filepath.Ext(base) == ".sqlite-shm" {
			return nil
		}
		if !copyDB && filepath.Ext(base) == ".sqlite" {
			return nil
		}
		dst := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, info.Mode().Perm()); err != nil {
			return err
		}
		return os.Chtimes(dst, info.ModTime(), info.ModTime())
	}))
}

func dumpPersistedNoteAndOntologyRows(t *testing.T, ctx context.Context, db *sql.DB) map[string][]string {
	t.Helper()
	queries := map[string]string{
		"notes":                                  `SELECT json_array(path,title,content_hash,indexer_version,mtime,size,note_key_full,note_key_base,path_len,first_segment_norm,format_id) FROM notes ORDER BY path`,
		"note_projection_state":                  `SELECT json_array(n.path,p.provider_version,p.projection_version,p.source_content_hash,p.status,p.diagnostic_code,p.diagnostic_detail) FROM note_projection_state p JOIN notes n ON n.id=p.note_id ORDER BY n.path`,
		"note_projection_diagnostics":            `SELECT json_array(n.path,d.ordinal,d.code,d.category,d.message,d.blocking,d.affected_operation,d.range_present,d.start_byte,d.end_byte) FROM note_projection_diagnostics d JOIN notes n ON n.id=d.note_id ORDER BY n.path,d.ordinal`,
		"note_projection_payloads":               `SELECT json_array(n.path,p.payload_json) FROM note_projection_payloads p JOIN notes n ON n.id=p.note_id ORDER BY n.path`,
		"note_property_values":                   `SELECT json_array(n.path,k.property_name,v.source,v.value_text,v.value_norm,v.value_kind,v.is_list,v.list_ordinal) FROM note_property_values v JOIN notes n ON n.id=v.note_id JOIN property_keys k ON k.property_id=v.property_id ORDER BY n.path,k.property_name,v.source,v.list_ordinal,v.value_text`,
		"note_tags":                              `SELECT json_array(n.path,t.tag_norm) FROM note_tags t JOIN notes n ON n.id=t.note_id ORDER BY n.path,t.tag_norm`,
		"note_search_terms":                      `SELECT json_array(n.path,s.scope,s.segment_ordinal,s.token_ordinal,s.token_text) FROM note_search_terms s JOIN notes n ON n.id=s.note_id ORDER BY n.path,s.scope,s.segment_ordinal,s.token_ordinal`,
		"note_fragment_targets":                  `SELECT json_array(n.path,f.target_kind,f.target_text,f.target_norm,f.ordinal) FROM note_fragment_targets f JOIN notes n ON n.id=f.note_id ORDER BY n.path,f.target_kind,f.ordinal,f.target_text`,
		"note_search_regions":                    `SELECT json_array(n.path,r.ordinal,r.origin,r.region_kind,r.region_text,r.media_type,r.range_present,r.start_byte,r.end_byte) FROM note_search_regions r JOIN notes n ON n.id=r.note_id ORDER BY n.path,r.ordinal`,
		"note_link_inputs":                       `SELECT json_array(n.path,l.lookup_key) FROM note_link_inputs l JOIN notes n ON n.id=l.note_id ORDER BY n.path,l.lookup_key`,
		"graph_doc_edges":                        `SELECT json_array(src_path,dst_path,kind,confidence,confidence_score,source_location,link_text) FROM graph_doc_edges ORDER BY src_path,dst_path,kind`,
		"ontology_nodes":                         `SELECT json_array(node_id,note_path,node_ref_json,node_kind,type_name,parent_node_id,parent_type_name,title,source_locator,fragment,block_id,display_label,locator_status,start_byte,end_byte,structural_fingerprint,relocation_fingerprint,schema_hash,record_identity_json) FROM ontology_nodes ORDER BY node_id`,
		"ontology_node_field_values":             `SELECT json_array(node_id,note_path,type_name,field_name,field_kind,source_kind,source_presence,source_value_kind,value_kind,value_text,value_norm,value_bool,value_int,value_real,value_date,value_datetime,target_node_id,target_ref_json,target_note_path,target_type_name,target_source_locator,reference_at,list_ordinal,schema_hash) FROM ontology_node_field_values ORDER BY node_id,field_name,list_ordinal,value_text`,
		"ontology_node_field_value_dependencies": `SELECT json_array(source_note_path,node_id,type_name,field_name,target_input,target_input_norm,resolved_target_note_path,resolved_target_type_name,schema_hash) FROM ontology_node_field_value_dependencies ORDER BY source_note_path,node_id,field_name,target_input`,
		"ontology_note_types":                    `SELECT json_array(note_path,type_name,schema_hash) FROM ontology_note_types ORDER BY note_path,type_name`,
		"ontology_note_state":                    `SELECT json_array(note_path,input_fingerprint,schema_hash,resolved_type) FROM ontology_note_state ORDER BY note_path`,
		"ontology_note_assessments":              `SELECT json_array(note_path,declared_type,resolved_type,assessment_json,has_issues,type_ambiguous,schema_hash) FROM ontology_note_assessments ORDER BY note_path`,
		"ontology_edges":                         `SELECT json_array(src_path,src_node_id,relation_name,dst_path,dst_node_id,dst_type,provenance,structural,schema_hash,occurrences_json) FROM ontology_edges ORDER BY src_path,src_node_id,relation_name,dst_path,dst_node_id,provenance`,
		"ontology_type_policies":                 `SELECT json_array(type_name,policy_json,schema_hash) FROM ontology_type_policies ORDER BY type_name`,
		"ontology_schema_state":                  `SELECT json_array(schema_hash,materialization_version,ready,error_json,broken_links_json) FROM ontology_schema_state ORDER BY loaded_at DESC LIMIT 1`,
	}
	out := make(map[string][]string, len(queries))
	for table, query := range queries {
		rows, err := db.QueryContext(ctx, query)
		require.NoError(t, err, "query %s", table)
		var values []string
		for rows.Next() {
			var line string
			require.NoError(t, rows.Scan(&line))
			values = append(values, line)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		out[table] = values
	}
	return out
}
