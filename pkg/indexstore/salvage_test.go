//go:build fts5

package indexstore

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/stretchr/testify/require"
)

const (
	noteRow = "note|test|small|note|note-format"
	codeRow = "code|test|small|code|code-format"
)

// seedPaidVectors gives the database at path a note vector and a code vector,
// each written by an older build in its own text format. The caller closes it.
func seedPaidVectors(t *testing.T, path string) *semdb.Store {
	t.Helper()
	store, err := sqlitefixture.Open(path)
	require.NoError(t, err)
	cacheNote(t, store, "small", "note")
	cacheCode(t, store, "small", "code")
	return store
}

func cacheNote(t *testing.T, store *semdb.Store, model, text string) {
	t.Helper()
	require.NoError(t, store.UpsertEmbeddingCache(t.Context(), []semdb.EmbeddingCacheEntry{
		{Provider: "test", Model: model, TextHash: embeddings.HashText(text), Vector: vectorOf(text), Format: "note-format"},
	}))
}

// cacheLegacyNote fills the note cache that builds before the Intel cache used.
func cacheLegacyNote(t *testing.T, store *semdb.Store, text string) {
	t.Helper()
	notes, err := embsqlite.OpenNotes(t.Context(), embsqlite.Borrowed(store.DB()), embsqlite.Options{
		Access: embsqlite.WriteIndex, Metadata: &embeddings.IndexMetadata{Provider: "test", Model: "small", Dimensions: 4},
	})
	require.NoError(t, err)
	require.NoError(t, notes.RestoreEmbeddingCache(t.Context(), []embsqlite.CachedVector{{Hash: embeddings.HashText(text), Vector: vectorOf(text)}}))
	require.NoError(t, notes.Close())
}

func cacheCode(t *testing.T, store *semdb.Store, model, text string) {
	t.Helper()
	code, err := embsqlite.OpenCode(t.Context(), embsqlite.Borrowed(store.DB()), embsqlite.Options{
		Access: embsqlite.WriteIndex, Metadata: &embeddings.IndexMetadata{Provider: "test", Model: model, Dimensions: 4},
	})
	require.NoError(t, err)
	require.NoError(t, code.RestoreEmbeddingCache(t.Context(), []embsqlite.CachedVector{{Hash: embeddings.HashText(text), Vector: vectorOf(text), Format: "code-format"}}))
	require.NoError(t, code.Close())
}

func vectorOf(text string) embeddings.Embedding {
	return embeddings.Embedding{float32(len(text)), float32(text[0]), float32(text[len(text)-1]), 1}
}

func execAll(t *testing.T, store *semdb.Store, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		_, err := store.DB().ExecContext(t.Context(), statement)
		require.NoError(t, err, statement)
	}
}

// paidVectors lists the vectors an index run over texts would find at path.
func paidVectors(t *testing.T, path string, texts ...string) []string {
	t.Helper()
	store, err := semdb.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	names := map[string]string{}
	for _, text := range texts {
		names[embeddings.HashText(text)] = text
	}
	rows, err := store.DB().QueryContext(t.Context(), `
		SELECT 'note', provider, model, text_hash, vector, format FROM intel_embedding_cache
		UNION ALL
		SELECT 'code', m.provider, m.model, content_hash, embedding, format FROM code_embedding_cache, code_index_meta m`)
	require.NoError(t, err)
	defer rows.Close()
	var found []string
	for rows.Next() {
		var lane, provider, model, hash, format string
		var vector []byte
		require.NoError(t, rows.Scan(&lane, &provider, &model, &hash, &vector, &format))
		text, known := names[hash]
		require.True(t, known, "unexpected vector for %s", hash)
		require.Equal(t, vectorBytes(vectorOf(text)...), vector)
		found = append(found, fmt.Sprintf("%s|%s|%s|%s|%s", lane, provider, model, text, format))
	}
	require.NoError(t, rows.Err())
	return found
}

func vectorBytes(values ...float32) []byte {
	var out []byte
	for _, value := range values {
		bits := math.Float32bits(value)
		out = append(out, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
	}
	return out
}

func requireNoLeftovers(t *testing.T, path string) {
	t.Helper()
	for _, suffix := range []string{"-wal", rebuildSuffix, rebuildSuffix + "-wal", rebuildSuffix + "-shm", rebuildSuffix + ".init.lock"} {
		require.NoFileExists(t, path+suffix)
	}
}

func TestClobberKeepsOnlyPaidVectors(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	store := seedPaidVectors(t, path)
	execAll(t, store, `INSERT INTO index_metadata(key, value) VALUES ('stale', '1')`)
	cacheLegacyNote(t, store, "legacy")
	execAll(t, store,
		`CREATE TABLE ontology_embedding_cache (provider TEXT, model TEXT, dimensions INTEGER, text_hash TEXT, vector BLOB, last_used_at INTEGER)`,
		fmt.Sprintf(`INSERT INTO ontology_embedding_cache VALUES ('test', 'small', 4, '%s', X'%X', 1)`, embeddings.HashText("interim"), vectorBytes(vectorOf("interim")...)))
	require.NoError(t, store.Close())

	salvage, err := Clobber(t.Context(), path, 0, false)
	require.NoError(t, err)
	require.Equal(t, Salvage{Kept: 4}, salvage)
	requireNoLeftovers(t, path)
	require.ElementsMatch(t, []string{noteRow, codeRow, "note|test|small|legacy|", "note|test|small|interim|"}, paidVectors(t, path, "note", "code", "legacy", "interim"))
	store, err = semdb.Open(path)
	require.NoError(t, err)
	var stale int
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM index_metadata WHERE key = 'stale'`).Scan(&stale))
	require.Zero(t, stale, "everything but the vectors is rebuilt")
	require.NoError(t, store.Close())

	salvage, err = Clobber(t.Context(), path, 0, true)
	require.NoError(t, err)
	require.Zero(t, salvage)
	require.NoFileExists(t, path)
}

// killedDatabase returns the path of a database with its paid vectors in the WAL
// alone, as a killed process leaves it. The SHM may be missing.
func killedDatabase(t *testing.T) string {
	t.Helper()
	live := filepath.Join(t.TempDir(), "db.sqlite")
	store := seedPaidVectors(t, live)
	path := filepath.Join(t.TempDir(), "db.sqlite")
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(live + suffix)
		require.NoError(t, err)
		require.NotEmpty(t, data)
		require.NoError(t, os.WriteFile(path+suffix, data, 0o600))
	}
	require.NoError(t, store.Close())
	return path
}

func TestClobberReadsVectorsOnlyTheWALHolds(t *testing.T) {
	t.Parallel()
	path := killedDatabase(t)
	salvage, err := Clobber(t.Context(), path, 0, false)
	require.NoError(t, err)
	require.Equal(t, Salvage{Kept: 2}, salvage)
	requireNoLeftovers(t, path)
	require.ElementsMatch(t, []string{noteRow, codeRow}, paidVectors(t, path, "note", "code"))
}

func TestClobberSurvivesADatabaseItCannotRead(t *testing.T) {
	t.Parallel()
	for name, content := range map[string][]byte{
		"garbage":   bytes.Repeat([]byte("not a database"), 1000),
		"truncated": []byte("SQLite format 3\x00"),
		"empty":     {},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			require.NoError(t, os.WriteFile(path, content, 0o600))
			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Zero(t, salvage.Kept)
			require.Empty(t, salvage.SetAside, "damage does not go away")
			require.NoFileExists(t, path)
			requireNoLeftovers(t, path)
		})
	}
}

// A permission or I/O error says nothing about what the database holds, so it
// may still be the only copy of its vectors.
func TestClobberSetsAsideADatabaseItCouldNotOpen(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not stop this user from reading")
	}
	for name, prepare := range map[string]func(t *testing.T, path string){
		"with links": func(*testing.T, string) {},
		// No file system links a directory, so this refuses after the database
		// and its WAL already have one.
		"without links": func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path+"-journal", 0o755)) },
	} {
		t.Run(name, func(t *testing.T) {
			path := killedDatabase(t)
			prepare(t, path)
			require.NoError(t, os.Chmod(path, 0))

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Zero(t, salvage.Kept)
			require.Error(t, salvage.Unread)
			require.NoFileExists(t, path)
			require.NoDirExists(t, path+"-journal")
			requireNoLeftovers(t, path)

			require.NoError(t, os.Chmod(salvage.SetAside, 0o600))
			require.NoError(t, removeFiles(salvage.SetAside+"-journal"))
			require.ElementsMatch(t, []string{noteRow, codeRow}, paidVectors(t, salvage.SetAside, "note", "code"))
		})
	}
}

// Clobber removes the old files only after this, so wherever it stops, one path
// has the database together with its WAL.
func TestSetAsideLeavesTheOldDatabaseWhole(t *testing.T) {
	t.Parallel()
	path := killedDatabase(t)
	aside, err := setAside(path)
	require.NoError(t, err)
	for _, suffix := range []string{"", "-wal"} {
		old, err := os.ReadFile(path + suffix)
		require.NoError(t, err)
		moved, err := os.ReadFile(aside + suffix)
		require.NoError(t, err)
		require.True(t, bytes.Equal(old, moved), suffix)
	}
	require.ElementsMatch(t, []string{noteRow, codeRow}, paidVectors(t, aside, "note", "code"))
}

// The copy is what matters. Folding the old WAL in first is optional, so a
// reader that prevents it must not hold up the rebuild.
func TestClobberDoesNotWaitForAReaderOfTheOldDatabase(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not replace an open file")
	}
	path := filepath.Join(t.TempDir(), "db.sqlite")
	store := seedPaidVectors(t, path)
	defer func() { require.NoError(t, store.Close()) }()
	reader, err := store.DB().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, reader.Rollback()) }()
	var rows int
	require.NoError(t, reader.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM intel_embedding_cache`).Scan(&rows))

	started := time.Now()
	salvage, err := Clobber(t.Context(), path, 0, false)
	require.NoError(t, err)
	require.Equal(t, 2, salvage.Kept)
	require.Less(t, time.Since(started), 25*time.Second, "SQLite's default busy wait is 30 seconds")
}

// Rebuild is also the way out of a database a newer build wrote.
func TestClobberKeepsVectorsOfOtherSchemaVersions(t *testing.T) {
	t.Parallel()
	for name, statements := range map[string][]string{
		"newer":         {`UPDATE rzm_migration_state SET version = 999`},
		"before format": {`ALTER TABLE code_embedding_cache DROP COLUMN format`, `UPDATE rzm_migration_state SET version = 12 WHERE domain != 'intel'`},
		"other tables":  {`DROP TABLE intel_embeddings`, `DROP TABLE index_metadata`, `DROP TABLE intel_chunks`},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			store := seedPaidVectors(t, path)
			execAll(t, store, `PRAGMA foreign_keys = OFF`)
			execAll(t, store, statements...)
			require.NoError(t, store.Close())

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Equal(t, 2, salvage.Kept)
			wantCode := codeRow
			if name == "before format" {
				wantCode = "code|test|small|code|"
			}
			require.ElementsMatch(t, []string{noteRow, wantCode}, paidVectors(t, path, "note", "code"))
		})
	}
}

// SQLite reads these rows without complaint, so only their content shows that
// they are damaged or cannot be attributed to a model.
func TestClobberLeavesBadRowsBehind(t *testing.T) {
	t.Parallel()
	hash := embeddings.HashText("bad")
	insert := func(provider string, dims int, key string, vector []byte) string {
		return fmt.Sprintf(`INSERT INTO intel_embedding_cache (provider, model, dimensions, text_hash, vector) VALUES ('%s', 'small', %d, '%s', X'%X')`, provider, dims, key, vector)
	}
	for name, statement := range map[string]string{
		"short vector":    insert("test", 4, hash, vectorBytes(1, 2, 3)),
		"zeroed vector":   insert("test", 4, hash, make([]byte, 16)),
		"NaN":             insert("test", 4, hash, vectorBytes(1, 2, float32(math.NaN()), 4)),
		"infinity":        insert("test", 4, hash, vectorBytes(1, 2, float32(math.Inf(1)), 4)),
		"short key":       insert("test", 4, hash[:63], vectorBytes(1, 2, 3, 4)),
		"key not hex":     insert("test", 4, "z"+hash[1:], vectorBytes(1, 2, 3, 4)),
		"no provider":     insert("", 4, hash, vectorBytes(1, 2, 3, 4)),
		"code dimensions": fmt.Sprintf(`INSERT INTO code_embedding_cache (content_hash, embedding, norm, dimensions, created_at) VALUES ('%s', X'%X', 0, 4, 1)`, hash, vectorBytes(1, 2, 3)),
		"changed values":  fmt.Sprintf(`INSERT INTO code_embedding_cache (content_hash, embedding, norm, dimensions, created_at) VALUES ('%s', X'%X', 5.4772, 4, 1)`, hash, vectorBytes(1, 2, 3, 0)),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			store := seedPaidVectors(t, path)
			execAll(t, store, statement)
			require.NoError(t, store.Close())

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Equal(t, 2, salvage.Kept)
			require.Error(t, salvage.Unread)
			require.ElementsMatch(t, []string{noteRow, codeRow}, paidVectors(t, path, "note", "code"))
		})
	}
}

// One metadata row names the model of every code vector. Without it they could
// have come from any model.
func TestClobberDropsCodeVectorsOfAnUnknownModel(t *testing.T) {
	t.Parallel()
	for name, statement := range map[string]string{
		"no row":   `DELETE FROM code_index_meta`,
		"no model": `UPDATE code_index_meta SET model = ''`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			store := seedPaidVectors(t, path)
			execAll(t, store, statement)
			require.NoError(t, store.Close())

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Equal(t, 1, salvage.Kept)
			require.EqualError(t, salvage.Unread, "embedding of an unknown provider or model")
			require.Equal(t, []string{noteRow}, paidVectors(t, path, "note", "code"))
		})
	}
}

// damagePages overwrites the pages that start where path holds vector.
func damagePages(t *testing.T, path string, vector embeddings.Embedding) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	const page = 4096
	start := bytes.Index(data, vectorBytes(vector...)[:1024]) / page * page
	require.Positive(t, start)
	copy(data[start:start+4*page], bytes.Repeat([]byte{0xA5}, 4*page))
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

// A lookup without a size uses the newest row's, so rows of an earlier size must
// not end up newer.
func TestClobberKeepsTheNewestSizeNewest(t *testing.T) {
	t.Parallel()
	sized := func(dims, i int) embeddings.Embedding {
		vector := make(embeddings.Embedding, dims)
		for j := range vector {
			vector[j] = float32(dims*1000 + i)
		}
		return vector
	}
	for name, age := range map[string]func(t *testing.T, store *semdb.Store, path string){
		"the note cache has the earlier size": func(t *testing.T, store *semdb.Store, _ string) {
			cacheLegacyNote(t, store, "earlier")
			require.NoError(t, store.Close())
		},
		"a page of the earlier size is damaged": func(t *testing.T, store *semdb.Store, path string) {
			require.NoError(t, store.Close())
			damagePages(t, path, sized(256, 40))
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			store, err := sqlitefixture.Open(path)
			require.NoError(t, err)
			var entries []semdb.EmbeddingCacheEntry
			for _, dims := range []int{256, 512} {
				for _, model := range []string{"small", "large"} {
					for i := range 90 {
						hash := embeddings.HashText(fmt.Sprint(dims, " ", i))
						entries = append(entries, semdb.EmbeddingCacheEntry{Provider: "test", Model: model, TextHash: hash, Vector: sized(dims, i)})
					}
				}
			}
			require.NoError(t, store.UpsertEmbeddingCache(t.Context(), entries))
			age(t, store, path)

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Greater(t, salvage.Kept, 320)
			store, err = semdb.Open(path)
			require.NoError(t, err)
			defer func() { require.NoError(t, store.Close()) }()
			for _, model := range []string{"small", "large"} {
				dims, err := store.EmbeddingCacheDimensions(t.Context(), "test", model)
				require.NoError(t, err)
				require.Equal(t, 512, dims, model)
			}
		})
	}
}

// The code cache serves one size. The configured one decides, since a newer row
// of another may be what a setting the user took back left behind.
func TestClobberKeepsCodeVectorsOfTheSizeInUse(t *testing.T) {
	t.Parallel()
	for _, configured := range []int{0, 4} {
		t.Run(fmt.Sprint("configured ", configured), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			store := seedPaidVectors(t, path)
			execAll(t, store, fmt.Sprintf(`INSERT INTO code_embedding_cache (content_hash, embedding, norm, dimensions, created_at) VALUES ('%s', X'%X', 0, 2, 1)`, embeddings.HashText("newer"), vectorBytes(1, 2)))
			require.NoError(t, store.Close())

			salvage, err := Clobber(t.Context(), path, configured, false)
			require.NoError(t, err)
			require.Equal(t, Salvage{Kept: 2}, salvage)
			store, err = semdb.Open(path)
			require.NoError(t, err)
			defer func() { require.NoError(t, store.Close()) }()
			var kept, recorded int
			require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT c.dimensions, m.dimensions FROM code_embedding_cache c, code_index_meta m`).Scan(&kept, &recorded))
			want := 2
			if configured > 0 {
				want = configured
			}
			require.Equal(t, [2]int{want, want}, [2]int{kept, recorded})
		})
	}
}

// The tables that search reads repeat the vectors of the code cache.
func TestClobberReadsCodeVectorsWithoutTheirCache(t *testing.T) {
	t.Parallel()
	recovered := []string{noteRow, "code|test|small|item|", "code|test|small|chunk|"}
	for name, test := range map[string]struct {
		lose string
		kept []string
	}{
		"older than the cache": {`DROP TABLE code_embedding_cache`, recovered},
		"emptied":              {`DELETE FROM code_embedding_cache`, recovered},
		"damaged":              {`INSERT INTO code_embedding_cache (content_hash, embedding, norm, dimensions, created_at) VALUES ('damaged', X'00', 0, 4, 1)`, append([]string{codeRow}, recovered...)},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			store := seedPaidVectors(t, path)
			row := func(text string) string {
				return fmt.Sprintf(`'%s', X'%X', 4, 1`, embeddings.HashText(text), vectorBytes(vectorOf(text)...))
			}
			execAll(t, store, test.lose,
				`INSERT INTO intel_code_anchors (id, anchor_id, lang, kind, path, symbol, start_byte, end_byte, start_line, end_line, fingerprint, updated_at) VALUES (1, 'a', 'go', 'func', 'a.go', 'A', 0, 1, 1, 1, 'f', 1)`,
				`INSERT INTO code_items (id, anchor_row_id, updated_at) VALUES (1, 1, 1)`,
				`INSERT INTO code_item_embeddings (item_row_id, content_hash, embedding, dimensions, created_at) VALUES (1, `+row("item")+`)`,
				`INSERT INTO code_chunk_embeddings (item_row_id, chunk_index, granularity, content_hash, embedding, dimensions, created_at) VALUES (1, 1, 'body', `+row("chunk")+`)`)
			require.NoError(t, store.Close())

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Equal(t, len(test.kept), salvage.Kept)
			require.ElementsMatch(t, test.kept, paidVectors(t, path, "note", "code", "item", "chunk"))
		})
	}
}

func TestClobberReadsAroundDamagedPages(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	store, err := sqlitefixture.Open(path)
	require.NoError(t, err)
	const total, dims = 600, 512
	var entries []semdb.EmbeddingCacheEntry
	vectors := map[string]embeddings.Embedding{}
	for i := range total {
		vector := make(embeddings.Embedding, dims)
		for j := range vector {
			vector[j] = float32(i + 1)
		}
		hash := embeddings.HashText(fmt.Sprint("text ", i))
		vectors[hash] = vector
		entries = append(entries, semdb.EmbeddingCacheEntry{Provider: "test", Model: "small", TextHash: hash, Vector: vector})
	}
	require.NoError(t, store.UpsertEmbeddingCache(t.Context(), entries))
	require.NoError(t, store.Close())

	damagePages(t, path, entries[total/2].Vector)

	salvage, err := Clobber(t.Context(), path, 0, false)
	require.NoError(t, err)
	require.Error(t, salvage.Unread)
	require.Greater(t, salvage.Kept, total*9/10, "damage in the middle must not hide the rows behind it")
	require.Less(t, salvage.Kept, total)

	store, err = semdb.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	hashes := make([]string, 0, total)
	for hash := range vectors {
		hashes = append(hashes, hash)
	}
	kept, err := store.EmbeddingCacheVectors(t.Context(), "test", "small", dims, hashes)
	require.NoError(t, err)
	require.Len(t, kept, salvage.Kept)
	for hash, vector := range kept {
		require.Equal(t, vectors[hash], vector, "a damaged vector must not be carried forward")
	}
}

// Each case is what a call that died at one step leaves behind.
// A database from before the vector cache holds its note vectors only in a vec0
// table, which reports damage and a passing read error alike.
func TestClobberReadsAroundVectorsTheVectorTableCannotRead(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	store := seedPaidVectors(t, path)
	texts := []string{"first", "second", "third", "fourth", "fifth"}
	vectors := map[string]embeddings.Embedding{}
	chunks := make([]codeanchor.IntelChunk, len(texts))
	for i, text := range texts {
		vectors[text] = vectorOf(text)
		chunks[i] = codeanchor.IntelChunk{ChunkID: text, OwnerID: "n", OwnerType: "ontology_node", Ord: i, Granularity: "node_body", ContentHash: embeddings.HashText(text), UpdatedAt: 1}
	}
	require.NoError(t, store.ReplaceIntelChunks(t.Context(), []string{"n"}, chunks))
	require.NoError(t, store.UpsertEmbeddings(t.Context(), vectors))
	execAll(t, store, `PRAGMA foreign_keys = OFF`, `DROP TABLE intel_embedding_cache`)
	execAll(t, store, `INSERT INTO ontology_node_embedding_state (chunk_id, node_id, note_path, type_name, node_kind, embedding_schema_signature, node_structure_fingerprint, source_content_hash, chunk_text_hash, chunk_granularity, provider, model, updated_at)
		SELECT chunk_id, 'n', 'n.md', 'T', 'NOTE', '', '', '', content_hash, 'node_body', 'test', 'small', 1 FROM intel_chunks`)
	// The third vector points at a block of vectors that is not there.
	execAll(t, store, `UPDATE intel_embeddings_vec_d4_rowids SET chunk_id = 99 WHERE rowid = (SELECT id FROM intel_chunks WHERE chunk_id = 'third')`)
	require.NoError(t, store.Close())

	salvage, err := Clobber(t.Context(), path, 0, false)
	require.NoError(t, err)
	require.ErrorContains(t, salvage.Unread, "opening blob failed")
	require.FileExists(t, salvage.SetAside, "a later read may reach the vector")
	require.ElementsMatch(t, []string{"note|test|small|first|", "note|test|small|second|", "note|test|small|fourth|", "note|test|small|fifth|", codeRow},
		paidVectors(t, path, append(texts, "code")...))
}

func TestClobberResumesAnInterruptedCall(t *testing.T) {
	t.Parallel()
	for name, interrupt := range map[string]func(t *testing.T, path string){
		"while creating the new database": func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path+rebuildSuffix, []byte("SQLite format 3\x00"), 0o600))
		},
		"while copying": func(t *testing.T, path string) {
			partial, err := sqlitefixture.Open(path + rebuildSuffix)
			require.NoError(t, err)
			cacheNote(t, partial, "small", "note")
			require.NoError(t, partial.Close())
		},
		"after copying, with the old database gone": func(t *testing.T, path string) {
			_, err := salvageEmbeddings(t.Context(), path, path+rebuildSuffix, 0)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, nil, 0o600))
		},
		"after copying, before an index run changed the code model": func(t *testing.T, path string) {
			stale, err := sqlitefixture.Open(path + rebuildSuffix)
			require.NoError(t, err)
			cacheCode(t, stale, "large", "stale")
			require.NoError(t, stale.Close())
		},
		"after the swap": func(t *testing.T, path string) {
			_, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db.sqlite")
			require.NoError(t, seedPaidVectors(t, path).Close())
			interrupt(t, path)

			salvage, err := Clobber(t.Context(), path, 0, false)
			require.NoError(t, err)
			require.Equal(t, 2, salvage.Kept)
			requireNoLeftovers(t, path)
			require.ElementsMatch(t, []string{noteRow, codeRow}, paidVectors(t, path, "note", "code"))
		})
	}
}

func TestClobberKeepsTheOldDatabaseWhenItCannotFinish(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	require.NoError(t, seedPaidVectors(t, path).Close())
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Clobber(canceled, path, 0, false)
	require.ErrorIs(t, err, context.Canceled)

	// Nothing can be written where a directory stands.
	require.NoError(t, removeDatabase(path+rebuildSuffix))
	require.NoError(t, os.MkdirAll(filepath.Join(path+rebuildSuffix, "in-the-way"), 0o755))
	_, err = Clobber(t.Context(), path, 0, false)
	require.ErrorContains(t, err, path+rebuildSuffix, "the error names the file it leaves behind")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, bytes.Equal(before, after), "the old database is untouched")
}
