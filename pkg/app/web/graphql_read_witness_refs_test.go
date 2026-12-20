package web

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

type countingWitnessNoteReader struct {
	*obsidian.Note
	contents atomic.Int64
}

func (r *countingWitnessNoteReader) GetContents(vault obsidian.VaultDefinition, path string) (string, error) {
	r.contents.Add(1)
	return r.Note.GetContents(vault, path)
}

func TestGraphQLReadCacheColdWitnessAndNodesRefsParityAndNegativeControls(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	const schemaSDL = `
type Product @node(paths: ["*.md", "products/*.md"]) {
  headline: String @field(source: "headline") @display(role: TITLE)
  sku: String @field(source: "sku") @identifier(preferred: true)
}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(schemaSDL), 0o644))
	const count = 30
	flatRefs := make([]string, 0, count+3)
	folderRefs := make([]string, 0, count)
	for i := range count {
		flatName := fmt.Sprintf("flat%03d.md", i)
		require.NoError(t, os.WriteFile(filepath.Join(root, flatName), []byte(fmt.Sprintf("---\ntype: Product\nheadline: Flat Product %03d\nsku: FLAT-%03d\naliases:\n  - FlatAlias%03d\n---\n# Flat %03d\n", i, i, i, i)), 0o644))
		flatRefs = append(flatRefs, flatName)

		folderRel := filepath.Join("products", fmt.Sprintf("folder%03d.md", i))
		require.NoError(t, os.MkdirAll(filepath.Join(root, "products"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, folderRel), []byte(fmt.Sprintf("---\ntype: Product\nheadline: Folder Product %03d\nsku: FLD-%03d\n---\n# Folder %03d\n", i, i, i)), 0o644))
		folderRefs = append(folderRefs, filepath.ToSlash(folderRel))
	}
	// Add mixed refs: preferred ID, alias, duplicate basename (root + nested), and a deletable note.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nested"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "dup.md"), []byte("---\ntype: Product\nheadline: Root Dup\n---\n# Root Dup\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nested", "dup.md"), []byte("---\ntype: Product\nheadline: Nested Dup\n---\n# Nested Dup\n"), 0o644))
	flatRefs = append(flatRefs, "FLAT-005", "FlatAlias007", "dup.md", "missing.md")

	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	vaultDef := obsidian.VaultDefinition{Name: "witness-refs", Path: root, Links: obsidian.LinkTypeBoth}
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	rt := &Runtime{IntelStore: store}
	rt.EnableIndexGate()
	rt.MarkIndexReady()
	rt.SetIgnoreMatcher(obsidian.LoadVaultIgnoreMatcher(root, vaultDef.Excludes))
	reader := &countingWitnessNoteReader{Note: &obsidian.Note{}}
	srv, err := NewServer(context.Background(), Config{
		Vault:         &repoconfig.Vault{Name: "witness-refs"},
		VaultPath:     root,
		VaultDef:      vaultDef,
		Runtime:       rt,
		NoteMetadata:  testkit.NoteMetadataIndexer(t),
		NotePathOwned: func(string, *paths.SymlinkCache) bool { return true },
	}, nil)
	require.NoError(t, err)
	srv.noteReader = reader
	t.Cleanup(func() { _ = srv.Close() })

	const homeTitlesQuery = `query HomeTitles($refs: [String!]!) {
  nodes(refs: $refs, first: 100) {
    items {
      requestedRef
      node { ... on NoteNode { path title resolvedType } }
      error { code }
    }
  }
}`

	// Cold memo on warm index: mixed flat + preferred ID + alias + ambiguous + missing.
	srv.reads.verifyRate = 1
	payload := map[string]any{"query": homeTitlesQuery, "variables": map[string]any{"refs": flatRefs}}
	first := postGraphQL(t, srv, payload)
	require.Equal(t, http.StatusOK, first.status, string(first.body))
	require.EqualValues(t, 0, reader.contents.Load(), "cold witness + nodes(refs:) must not open note bodies on disk")

	items := replyData(t, first)["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, len(flatRefs))
	require.Equal(t, "Flat Product 000", items[0].(map[string]any)["node"].(map[string]any)["title"])
	require.Equal(t, "flat005.md", items[count].(map[string]any)["node"].(map[string]any)["path"])
	require.Equal(t, "Flat Product 005", items[count].(map[string]any)["node"].(map[string]any)["title"])
	require.Equal(t, "flat007.md", items[count+1].(map[string]any)["node"].(map[string]any)["path"])
	require.Nil(t, items[count+2].(map[string]any)["node"], "ambiguous dup.md must remain unresolved")
	require.Nil(t, items[count+3].(map[string]any)["node"], "missing.md must remain unresolved")

	// Immediate repeat hits cache with byte-identical body and zero verification mismatches.
	second := postGraphQL(t, srv, payload)
	require.Equal(t, first.body, second.body)

	// Negative control: folder-qualified paths on fresh cold memo open zero note bodies and race-free concurrently.
	srv.refPaths = refPathMemo{}
	reader.contents.Store(0)
	folderPayload := map[string]any{"query": homeTitlesQuery, "variables": map[string]any{"refs": folderRefs}}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reply := postGraphQL(t, srv, folderPayload)
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
			gotItems := replyData(t, reply)["nodes"].(map[string]any)["items"].([]any)
			require.Len(t, gotItems, count)
			require.Equal(t, "Folder Product 000", gotItems[0].(map[string]any)["node"].(map[string]any)["title"])
		}()
	}
	wg.Wait()
	require.EqualValues(t, 0, reader.contents.Load(), "folder-qualified witness + nodes(refs:) must not open note bodies on disk")

	// Flush async read-cache verification before deleting files on disk.
	var flushed ReadCacheMetrics
	srv.reads.record = func(metrics ReadCacheMetrics) { flushed = metrics }
	srv.reads.Close()
	for _, stats := range flushed.Queries {
		require.Zero(t, stats.Mismatches, "verified cache hits must match fresh execution")
	}

	// Deleting a resolved flat note on disk invalidates witness immediately before watcher publication.
	srvDel, err := NewServer(context.Background(), Config{
		Vault:         &repoconfig.Vault{Name: "witness-refs"},
		VaultPath:     root,
		VaultDef:      vaultDef,
		Runtime:       rt,
		NoteMetadata:  testkit.NoteMetadataIndexer(t),
		NotePathOwned: func(string, *paths.SymlinkCache) bool { return true },
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = srvDel.Close() })

	beforeDelete := postGraphQL(t, srvDel, payload)
	require.Equal(t, http.StatusOK, beforeDelete.status, string(beforeDelete.body))
	require.NotNil(t, replyData(t, beforeDelete)["nodes"].(map[string]any)["items"].([]any)[0].(map[string]any)["node"])

	require.NoError(t, os.Remove(filepath.Join(root, "flat000.md")))
	afterDelete := postGraphQL(t, srvDel, payload)
	require.Equal(t, http.StatusOK, afterDelete.status, string(afterDelete.body))
	afterItems := replyData(t, afterDelete)["nodes"].(map[string]any)["items"].([]any)
	require.Nil(t, afterItems[0].(map[string]any)["node"], "deleted flat000.md must immediately return null")

	// Also verify cold memo after deletion (never cached a stale path).
	srvDel.refPaths = refPathMemo{}
	afterDeleteCold := postGraphQL(t, srvDel, payload)
	require.Equal(t, http.StatusOK, afterDeleteCold.status, string(afterDeleteCold.body))
	require.Nil(t, replyData(t, afterDeleteCold)["nodes"].(map[string]any)["items"].([]any)[0].(map[string]any)["node"])
}
