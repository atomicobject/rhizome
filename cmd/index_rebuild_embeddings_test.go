package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

// countingEmbeddingServer is a paid provider that records every text it is sent
// and answers each with a vector only that model and text produce.
func countingEmbeddingServer(t *testing.T) (endpoint string, takeTexts func() []string) {
	t.Helper()
	var mu sync.Mutex
	var texts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
			// The provider's own size is 8.
			Dimensions int `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if request.Dimensions == 0 {
			request.Dimensions = 8
		}
		mu.Lock()
		texts = append(texts, request.Input...)
		mu.Unlock()
		data := make([]map[string]any, len(request.Input))
		for i, text := range request.Input {
			sum := sha256.Sum256([]byte(request.Model + "\n" + text))
			vector := make([]float32, request.Dimensions)
			for j := range vector {
				vector[j] = float32(sum[j]) + 1
			}
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": vector}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}))
	t.Cleanup(server.Close)
	return server.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		taken := texts
		texts = nil
		return taken
	}
}

// embeddedRebuildVault has a typed note, a plain note and code, so every
// embedding lane pays for text.
func embeddedRebuildVault(t *testing.T, endpoint string) string {
	t.Helper()
	t.Setenv("RHIZOME_OPENAI_API_KEY", "fake-test-api-key")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("HOME", t.TempDir())
	vault := t.TempDir()
	settings := "\n  enabled: true\n  provider: openai\n  model: text-embedding-3-small\n  endpoint: " + endpoint + "\n  dimensions: 8\n"
	for rel, content := range map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: [\"notes/*.md\"]\ncode:\n  enabled: true\n  goRoots: [src]\nnoteEmbeddings:" + settings + "codeEmbeddings:" + settings,
		".rhizome/ontology/schema.graphql": "type Decision @node(paths: [\"notes/decision-*.md\"]) { summary: String }\n",
		"notes/decision-cache.md":          "---\nsummary: Cache embeddings\n---\n# Cache embeddings\n\nReuse vectors when content is unchanged.\n\n## Consequences\n\nRebuilds stay cheap.\n",
		"notes/guide.md":                   "# Guide\n\nUntyped guidance.\n\n## Usage\n\nRun the index after edits.\n",
		"src/foo.go":                       "package fixture\n\n// Foo computes a result.\nfunc Foo() int { return 1 }\n\n// Bar computes another result.\nfunc Bar() int { return 2 }\n",
	} {
		path := filepath.Join(vault, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return vault
}

func rebuildTestIndex(t *testing.T, vault string, args ...string) string {
	t.Helper()
	_, stderr, err := runCLIWithVault(t, append([]string{"index", "--in-process", "--vault", vault}, args...), "", vault)
	require.NoError(t, err, stderr)
	return stderr
}

func execRebuildTestIndex(t *testing.T, vault string, statements ...string) {
	t.Helper()
	store, err := semdb.Open(repoconfig.UnifiedIndexPath(vault, ""))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	for _, statement := range statements {
		_, err := store.DB().ExecContext(context.Background(), statement)
		require.NoError(t, err, statement)
	}
}

// publishedVectors returns the vector search uses for each chunk.
func publishedVectors(t *testing.T, vault string) map[string][]byte {
	t.Helper()
	store, err := semdb.Open(repoconfig.UnifiedIndexPath(vault, ""))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	rows, err := store.DB().QueryContext(context.Background(), `SELECT c.chunk_id, v.embedding FROM intel_embeddings_vec_d8 v JOIN intel_chunks c ON c.id = v.chunk_id`)
	require.NoError(t, err)
	defer rows.Close()
	vectors := map[string][]byte{}
	for rows.Next() {
		var chunk string
		var vector []byte
		require.NoError(t, rows.Scan(&chunk, &vector))
		vectors[chunk] = vector
	}
	require.NoError(t, rows.Err())
	return vectors
}

func TestRebuildSendsNoUnchangedTextToTheProvider(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts(), "the first index must embed the fixture")
	before := publishedVectors(t, vault)
	require.NotEmpty(t, before)

	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts(), "a rebuild over unchanged text must not pay for it again")
	require.Equal(t, before, publishedVectors(t, vault), "every chunk keeps the vector its own text produced")

	require.NoError(t, os.WriteFile(filepath.Join(vault, "notes", "guide.md"), []byte("# Guide\n\nUntyped guidance.\n\n## Usage\n\nRun the index after every edit.\n"), 0o600))
	rebuildTestIndex(t, vault, "--rebuild")
	require.Len(t, takeTexts(), 1, "only the edited section is new text")
}

func editRebuildTestConfig(t *testing.T, vault, old, replacement string) {
	t.Helper()
	path := filepath.Join(vault, ".rhizome", "config.yml")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(content), old)
	require.NoError(t, os.WriteFile(path, bytes.ReplaceAll(content, []byte(old), []byte(replacement)), 0o600))
}

// Without a configured size, the provider learns it only from a response, so
// the index can record a size of zero.
func TestRebuildWithoutConfiguredDimensionsSendsNoUnchangedText(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	editRebuildTestConfig(t, vault, "  dimensions: 8\n", "")
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts())
	before := publishedVectors(t, vault)

	for range 2 {
		output := rebuildTestIndex(t, vault, "--rebuild")
		require.Empty(t, takeTexts())
		require.NotContains(t, output, "could not be read")
		require.NoError(t, embsqlite.ValidateExisting(t.Context(), embsqlite.File(repoconfig.UnifiedIndexPath(vault, "")), embsqlite.Notes,
			embeddings.IndexMetadata{Provider: "openai", Model: "text-embedding-3-small"}), "search must accept the index")
		require.Equal(t, before, publishedVectors(t, vault))
	}
}

// No note reports a size to the note index here, and search rejects an index
// without one.
func TestRebuildOfAVaultThatEmbedsOnlyCodeStaysSearchable(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	editRebuildTestConfig(t, vault, "  dimensions: 8\n", "")
	require.NoError(t, os.RemoveAll(filepath.Join(vault, "notes")))
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts())

	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts())
	stdout, stderr, err := runCLIWithVault(t, []string{"search", "computes a result", "--timeout", "0s"}, "", vault)
	require.NoError(t, err, stderr)
	require.Contains(t, stdout, "src/foo.go")
}

// Only a response shows that the kept vectors are no longer the provider's size,
// and a search is the first to get one. Its message must name the way out.
func TestSearchAfterTheConfiguredDimensionsAreRemovedNamesTheWayOut(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	editRebuildTestConfig(t, vault, "dimensions: 8", "dimensions: 4")
	rebuildTestIndex(t, vault)
	editRebuildTestConfig(t, vault, "  dimensions: 4\n", "")
	rebuildTestIndex(t, vault, "--rebuild")
	takeTexts()

	search := func() string {
		stdout, stderr, err := runCLIWithVault(t, []string{"search", "reuse vectors", "--timeout", "0s"}, "", vault)
		require.NoError(t, err, stderr)
		return stdout + stderr
	}
	require.Contains(t, search(), "`rzm index --rebuild --discard-embeddings` if the configured dimensions changed")
	rebuildTestIndex(t, vault, "--rebuild", "--discard-embeddings")
	require.NotContains(t, search(), "--discard-embeddings")
}

// Removing the configured size leaves vectors of two sizes behind. The first
// rebuild may pay for the new size, but no later one may pay again.
func TestRebuildPaysOnceAfterTheConfiguredDimensionsAreRemoved(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	editRebuildTestConfig(t, vault, "dimensions: 8", "dimensions: 4")
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts())

	editRebuildTestConfig(t, vault, "  dimensions: 4\n", "")
	require.NoError(t, os.WriteFile(filepath.Join(vault, "notes", "guide.md"), []byte("# Guide\n\nUntyped guidance.\n\n## Usage\n\nRun the index after every edit.\n"), 0o600))
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts())

	rebuildTestIndex(t, vault, "--rebuild")
	takeTexts()
	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts())

	// The code index holds one size, and only a new vector shows that it is no
	// longer the provider's. An index run names the way out, and a rebuild takes it.
	require.NoError(t, os.WriteFile(filepath.Join(vault, "src", "foo.go"), []byte("package fixture\n\n// Foo computes a new result.\nfunc Foo() int { return 3 }\n"), 0o600))
	_, _, err := runCLIWithVault(t, []string{"index", "--in-process", "--vault", vault}, "", vault)
	require.ErrorContains(t, err, "run `rzm index --rebuild`")
	require.Contains(t, rebuildTestIndex(t, vault, "--rebuild"), "starting over without the code embeddings of the old size")
	takeTexts()
	after := publishedVectors(t, vault)
	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts())
	require.Equal(t, after, publishedVectors(t, vault))
}

// Notes and code set their sizes apart, so a new size for code says nothing about
// the notes.
func TestRebuildThatStartsOverForCodeSendsNoUnchangedNote(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	editRebuildTestConfig(t, vault, "dimensions: 8", "dimensions: 4")
	editRebuildTestConfig(t, vault, "dimensions: 4\ncodeEmbeddings:", "dimensions: 8\ncodeEmbeddings:")
	rebuildTestIndex(t, vault)
	first := takeTexts()
	before := publishedVectors(t, vault)
	require.NotEmpty(t, before)

	editRebuildTestConfig(t, vault, "  dimensions: 4\n", "")
	require.NoError(t, os.WriteFile(filepath.Join(vault, "src", "foo.go"), []byte("package fixture\n\n// Baz computes a new result.\nfunc Baz() int { return 3 }\n"), 0o600))
	require.Contains(t, rebuildTestIndex(t, vault, "--rebuild"), "starting over without the code embeddings of the old size")
	sent := takeTexts()
	require.NotEmpty(t, sent)
	for _, text := range sent {
		require.NotContains(t, first, text)
	}
	require.Subset(t, publishedVectors(t, vault), before, "code now has vectors of this size too")
}

// The code cache serves one size, so the configured one decides which vectors stay.
func TestRebuildKeepsCodeVectorsOfTheConfiguredSize(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts())
	execRebuildTestIndex(t, vault, `INSERT INTO code_embedding_cache (content_hash, embedding, norm, dimensions, created_at) VALUES ('`+embeddings.HashText("newer")+`', X'0000803F', 1, 1, 1)`)

	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts())
}

// A database from before the vector cache holds its paid vectors only in the
// vector tables, whether the rebuild is explicit or recovery resets the domain.
func TestRebuildAndRecoveryReuseVectorsFromBeforeTheVectorCache(t *testing.T) {
	beforeCache := []string{
		`DROP TABLE intel_embedding_cache`,
		`DELETE FROM emb_embedding_cache`,
		`DELETE FROM index_metadata WHERE key = 'intel_embedding_cache_note_backfill'`,
	}
	for _, test := range []struct {
		name      string
		plainOnly bool
		noSize    bool
		state     string
		args      []string
	}{
		{name: "rebuild typed notes", state: `UPDATE rzm_migration_state SET version = 77 WHERE domain = 'intel'`, args: []string{"--rebuild"}},
		{name: "rebuild plain notes", plainOnly: true, state: `UPDATE rzm_migration_state SET version = 77 WHERE domain = 'intel'`, args: []string{"--rebuild"}},
		{name: "rebuild plain notes without configured dimensions", plainOnly: true, noSize: true, state: `UPDATE rzm_migration_state SET version = 77 WHERE domain = 'intel'`, args: []string{"--rebuild"}},
		{name: "rebuild plain notes after a finished backfill lost its cache", plainOnly: true, state: `INSERT INTO index_metadata (key, value) VALUES ('intel_embedding_cache_note_backfill', '1')`, args: []string{"--rebuild"}},
		{name: "recover typed notes", state: `UPDATE rzm_migration_state SET version = 40 WHERE domain = 'intel'`},
		{name: "recover plain notes", plainOnly: true, state: `UPDATE rzm_migration_state SET version = 40 WHERE domain = 'intel'`},
	} {
		t.Run(test.name, func(t *testing.T) {
			endpoint, takeTexts := countingEmbeddingServer(t)
			vault := embeddedRebuildVault(t, endpoint)
			if test.plainOnly {
				require.NoError(t, os.RemoveAll(filepath.Join(vault, ".rhizome", "ontology")))
			}
			if test.noSize {
				editRebuildTestConfig(t, vault, "  dimensions: 8\n", "")
			}
			rebuildTestIndex(t, vault)
			require.NotEmpty(t, takeTexts())
			before := publishedVectors(t, vault)
			require.NotEmpty(t, before)

			execRebuildTestIndex(t, vault, append(beforeCache, test.state)...)
			rebuildTestIndex(t, vault, test.args...)
			require.Empty(t, takeTexts())
			require.Equal(t, before, publishedVectors(t, vault))
		})
	}
}

// An index from a newer rzm asks for an update, not a rebuild. Someone who
// rebuilds it anyway must not pay for their embeddings again.
func TestRebuildOfANewerIndexSendsNoUnchangedText(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	rebuildTestIndex(t, vault)
	require.NotEmpty(t, takeTexts())
	before := publishedVectors(t, vault)
	execRebuildTestIndex(t, vault, `UPDATE rzm_migration_state SET version = 999 WHERE domain = 'intel'`)

	_, _, err := runCLIWithVault(t, []string{"index", "--in-process", "--vault", vault}, "", vault)
	require.ErrorContains(t, err, "rzm update")
	require.NotContains(t, err.Error(), "--rebuild")
	require.Empty(t, takeTexts())

	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts())
	require.Equal(t, before, publishedVectors(t, vault))
}

func TestRebuildUnderAnotherModelUsesOnlyThatModelsVectors(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	rebuildTestIndex(t, vault)
	first := takeTexts()
	before := publishedVectors(t, vault)

	editRebuildTestConfig(t, vault, "text-embedding-3-small", "text-embedding-3-large")
	rebuildTestIndex(t, vault, "--rebuild")
	require.ElementsMatch(t, first, takeTexts(), "the new model has embedded none of these texts")
	after := publishedVectors(t, vault)
	require.Len(t, after, len(before))
	for chunk, vector := range after {
		require.NotEqual(t, before[chunk], vector, "chunk %s must not keep the other model's vector", chunk)
	}

	rebuildTestIndex(t, vault, "--rebuild")
	require.Empty(t, takeTexts())
	require.Equal(t, after, publishedVectors(t, vault))
}

func TestRebuildDiscardsEmbeddingsOnRequest(t *testing.T) {
	endpoint, takeTexts := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	rebuildTestIndex(t, vault)
	first := takeTexts()

	_, _, err := runCLIWithVault(t, []string{"index", "--in-process", "--vault", vault, "--discard-embeddings"}, "", vault)
	require.EqualError(t, err, "--discard-embeddings requires --rebuild")

	rebuildTestIndex(t, vault, "--rebuild", "--discard-embeddings")
	require.ElementsMatch(t, first, takeTexts())
}

func TestRebuildReportsTheEmbeddingsItKept(t *testing.T) {
	endpoint, _ := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	rebuildTestIndex(t, vault)
	require.Regexp(t, `kept [1-9]\d* embeddings\n`, rebuildTestIndex(t, vault, "--rebuild"))

	require.NoError(t, os.WriteFile(repoconfig.UnifiedIndexPath(vault, ""), []byte("not a database"), 0o600))
	require.Regexp(t, `no embeddings could be kept: .*file is not a database\n`, rebuildTestIndex(t, vault, "--rebuild"))
}

// Turning search on, or changing its model, after an index run leaves nothing waiting for a provider,
// so status has to look at what the index stores.
func TestStatusSaysWhenTheIndexHasNoUsableEmbeddings(t *testing.T) {
	endpoint, _ := countingEmbeddingServer(t)
	vault := embeddedRebuildVault(t, endpoint)
	config := filepath.Join(vault, ".rhizome", "config.yml")
	on, err := os.ReadFile(config)
	require.NoError(t, err)
	status := func() string {
		out, _, err := runCLIWithVault(t, []string{"status", "--vault", vault}, "", vault)
		require.NoError(t, err)
		return out
	}
	require.NoError(t, os.WriteFile(config, bytes.ReplaceAll(on, []byte("enabled: true\n  provider"), []byte("enabled: false\n  provider")), 0o600))
	rebuildTestIndex(t, vault)
	require.Contains(t, status(), "Search   text only: semantic search is off")

	require.NoError(t, os.WriteFile(config, on, 0o600))
	require.Contains(t, status(), "Search   semantic (openai text-embedding-3-small); the index has no embeddings yet, so run `rzm index --rebuild`")
	rebuildTestIndex(t, vault, "--rebuild")
	require.Contains(t, status(), "Search   semantic (openai text-embedding-3-small)\n")

	require.NoError(t, os.WriteFile(config, bytes.ReplaceAll(on, []byte("3-small"), []byte("3-large")), 0o600))
	// An edit indexed with the new model waiting for its key must not hide that.
	t.Setenv("RHIZOME_OPENAI_API_KEY", "")
	require.NoError(t, os.WriteFile(filepath.Join(vault, "notes", "guide.md"), []byte("# Guide\n\nEdited.\n"), 0o600))
	rebuildTestIndex(t, vault)
	t.Setenv("RHIZOME_OPENAI_API_KEY", "fake-test-api-key")
	mismatch := "the index has other embeddings (model mismatch: have text-embedding-3-small, expected text-embedding-3-large), so run `rzm index --rebuild`"
	require.Contains(t, status(), mismatch)
	execRebuildTestIndex(t, vault, `DELETE FROM code_index_meta`)
	require.Contains(t, status(), mismatch, "code without embeddings must not hide it")
	rebuildTestIndex(t, vault, "--rebuild")
	require.Contains(t, status(), "Search   semantic (openai text-embedding-3-large)\n")
}
