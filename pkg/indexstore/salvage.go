package indexstore

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// salvageBatchSize bounds the vectors held in memory at once.
const salvageBatchSize = 200

// rebuildSuffix names the database that is about to replace an index.
const rebuildSuffix = ".rebuild"

// Salvage reports the embedding vectors Clobber kept.
type Salvage struct {
	Kept int
	// Unread is the first damage that hid vectors of the old database, or nil.
	Unread error
}

// Clobber replaces the index database at path, which no process may have open,
// with one that holds only its embedding vectors, or removes it when there are
// none. The vectors cost money, and depend only on the text, provider, model and
// dimensions they are keyed by, so every other table can be rebuilt around them.
// discardEmbeddings drops them too.
//
// The old database may be damaged, from another schema version or not a
// database at all. Whatever cannot be read is reported in Salvage and never
// fails the call. An error means the vectors could not be written, the old
// database is in use, or ctx ended; no vector is lost then.
//
// The vectors are complete in a second file before the old one is touched, and
// one rename swaps them. A call that stopped earlier leaves that file, and the
// next call adds to it.
func Clobber(ctx context.Context, path string, discardEmbeddings bool) (Salvage, error) {
	next := path + rebuildSuffix
	var salvage Salvage
	if !discardEmbeddings && (fileExists(path) || fileExists(next)) {
		var err error
		salvage, err = salvageEmbeddings(ctx, path, next)
		if sqliteutil.IsCorruptError(err) || semdb.IsSchemaIncompatibleError(err) {
			// Damage to the old database is tolerated, so this is what an
			// interrupted call left.
			if err = removeDatabase(next); err == nil {
				salvage, err = salvageEmbeddings(ctx, path, next)
			}
		}
		if err != nil {
			return salvage, err
		}
	}
	if err := removeFiles(next + ".init.lock"); err != nil {
		return salvage, err
	}
	if salvage.Kept == 0 {
		return salvage, errors.Join(removeDatabase(next), removeDatabase(path))
	}
	// Folding the WAL in, where the old database still can, keeps it whole up
	// to the rename. A WAL left beside the new database would be replayed into it.
	if old, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(path, sqliteutil.DSNOptions{ExistingWrite: true}), sqliteutil.Options{MaxOpenConns: 1}); err == nil {
		_ = sqliteutil.Checkpoint(ctx, old, true)
		_ = old.Close()
	}
	if err := removeFiles(path+"-wal", path+"-shm", path+"-journal"); err != nil {
		return salvage, err
	}
	return salvage, os.Rename(next, path)
}

// salvageEmbeddings copies the vectors of the index database at oldPath into the
// one at newPath, which it creates or, after an interrupted call, extends. The
// old database wins where both have a vector.
func salvageEmbeddings(ctx context.Context, oldPath, newPath string) (Salvage, error) {
	store, err := semdb.OpenWithOptions(newPath, semdb.OpenOptions{Context: ctx})
	if err != nil {
		return Salvage{}, err
	}
	salvage, err := salvageInto(ctx, store, oldPath)
	if err == nil {
		err = sqliteutil.Checkpoint(ctx, store.DB(), true)
	}
	if err = errors.Join(err, store.Close()); err != nil {
		return salvage, err
	}
	// Clobber moves this one file, so nothing may remain in its WAL.
	if wal, err := os.Stat(newPath + "-wal"); err == nil && wal.Size() > 0 {
		return salvage, fmt.Errorf("%s-wal still holds %d bytes", newPath, wal.Size())
	}
	return salvage, nil
}

func salvageInto(ctx context.Context, store *semdb.Store, oldPath string) (Salvage, error) {
	var salvage Salvage
	code, err := embsqlite.OpenCode(ctx, embsqlite.Borrowed(store.DB()), embsqlite.Options{Access: embsqlite.WriteIndex})
	if err != nil {
		return salvage, err
	}
	defer code.Close()
	if fileExists(oldPath) {
		if salvage.Unread, err = copyVectors(ctx, oldPath, store, code); err != nil {
			return salvage, err
		}
	}
	err = store.DB().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM intel_embedding_cache) + (SELECT COUNT(*) FROM code_embedding_cache)`).Scan(&salvage.Kept)
	return salvage, err
}

// vectorCache is a content cache a rebuild must not lose. Its columns are
// provider, model, dimensions, text hash and vector.
type vectorCache struct{ table, columns, join string }

// The note and code caches name their provider and model once, in a metadata row.
const (
	keyedColumns   = "c.provider, c.model, c.dimensions, c.text_hash, c.vector"
	unkeyedColumns = "COALESCE(m.provider, ''), COALESCE(m.model, ''), c.dimensions, c.content_hash, c.embedding"
)

// intelCaches are copied to the Intel cache, the most authoritative first.
var intelCaches = []vectorCache{
	{"intel_embedding_cache", keyedColumns, ""},
	{"ontology_embedding_cache", keyedColumns, ""}, // What interim builds called it.
	{"emb_embedding_cache", unkeyedColumns, "LEFT JOIN emb_index_meta m ON m.id = 1 AND m.dimensions = c.dimensions"},
}

var codeCache = vectorCache{"code_embedding_cache", unkeyedColumns, "LEFT JOIN code_index_meta m ON m.id = 1 AND m.dimensions = c.dimensions"}

// copyVectors copies the first vector it finds for each key from the database at
// path. unread is the first damage it met.
func copyVectors(ctx context.Context, path string, store *semdb.Store, code *embsqlite.CodeStore) (unread, err error) {
	// tolerate records damage and passes on what is not damage.
	tolerate := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if sqliteutil.IsBusyOrLocked(err) {
			return err
		}
		if unread == nil {
			unread = err
		}
		return nil
	}
	old, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(path, sqliteutil.DSNOptions{ReadOnly: true}), sqliteutil.Options{MaxOpenConns: 1})
	if err != nil {
		err = tolerate(err)
		return unread, err
	}
	defer old.Close()
	// A read error in a memory-mapped page would crash the process.
	if _, err := old.ExecContext(ctx, `PRAGMA mmap_size = 0`); err != nil {
		if err := tolerate(err); err != nil {
			return unread, err
		}
	}

	copyRows := func(query string, write func([]vectorRow) error) (damage, err error) {
		rows, err := old.QueryContext(ctx, query)
		if err != nil {
			return err, tolerate(err)
		}
		defer rows.Close()
		var batch []vectorRow
		for rows.Next() {
			var row vectorRow
			if err := row.scan(rows.Scan); err != nil {
				if err := tolerate(err); err != nil {
					return nil, err
				}
				continue
			}
			if batch = append(batch, row); len(batch) == salvageBatchSize {
				if err := write(batch); err != nil {
					return nil, err
				}
				batch = batch[:0]
			}
		}
		if err := write(batch); err != nil {
			return nil, err
		}
		return rows.Err(), tolerate(rows.Err())
	}
	type key struct {
		provider, model, hash string
		dimensions            int
	}
	copied := map[key]bool{}
	writeIntel := func(rows []vectorRow) error {
		var entries []semdb.EmbeddingCacheEntry
		for _, row := range rows {
			k := key{row.provider, row.model, row.hash, len(row.vector)}
			if !copied[k] {
				copied[k] = true
				entries = append(entries, semdb.EmbeddingCacheEntry{Provider: row.provider, Model: row.model, TextHash: row.hash, Vector: row.vector, Format: row.format})
			}
		}
		return store.UpsertEmbeddingCache(ctx, entries)
	}
	writeCode := func(rows []vectorRow) error {
		if len(rows) == 0 {
			return nil
		}
		// One metadata row names the model of the whole code cache. A database
		// of another model resets it, so vectors of two models never mix.
		if err := code.ValidateOrInitMetadata(ctx, embeddings.IndexMetadata{Provider: rows[0].provider, Model: rows[0].model, Dimensions: len(rows[0].vector)}); err != nil {
			return err
		}
		vectors := make([]embsqlite.CachedVector, len(rows))
		for i, row := range rows {
			vectors[i] = embsqlite.CachedVector{Hash: row.hash, Vector: row.vector, Format: row.format}
		}
		return code.RestoreEmbeddingCache(ctx, vectors)
	}

	copyCache := func(cache vectorCache, write func([]vectorRow) error) error {
		var columns, formats int
		if err := old.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(name = 'format'), 0) FROM pragma_table_info(?)`, cache.table).Scan(&columns, &formats); err != nil {
			return tolerate(err)
		}
		if columns == 0 {
			return nil
		}
		format := "''" // Before caches recorded it.
		if formats > 0 {
			format = "c.format"
		}
		query := fmt.Sprintf(`SELECT %s, %s FROM %s c %s ORDER BY c.rowid`, cache.columns, format, cache.table, cache.join)
		damage, err := copyRows(query, write)
		if err == nil && damage != nil {
			// Damage stops a scan where it lies. The other direction reaches
			// the rows behind it.
			_, err = copyRows(query+" DESC", write)
		}
		return err
	}

	for _, cache := range intelCaches {
		if err := copyCache(cache, writeIntel); err != nil {
			return unread, err
		}
	}
	published, err := semdb.PublishedVectorRows(ctx, old, unread != nil)
	if err != nil {
		if err := tolerate(err); err != nil {
			return unread, err
		}
	}
	for _, query := range published {
		if _, err := copyRows(query, writeIntel); err != nil {
			return unread, err
		}
	}
	err = copyCache(codeCache, writeCode)
	return unread, err
}

type vectorRow struct {
	provider, model, hash, format string
	vector                        embeddings.Embedding
}

// scan reads one row and rejects a key or vector the provider cannot have
// produced: zeroed pages and torn values survive SQLite's own checks.
func (r *vectorRow) scan(scan func(...any) error) error {
	var dimensions int
	var blob []byte
	if err := scan(&r.provider, &r.model, &dimensions, &r.hash, &blob, &r.format); err != nil {
		return err
	}
	if r.provider == "" || r.model == "" {
		return errors.New("embedding of an unknown provider or model")
	}
	if hash, err := hex.DecodeString(r.hash); err != nil || len(hash) != 32 {
		return errors.New("damaged embedding key")
	}
	if dimensions <= 0 || len(blob) != dimensions*4 {
		return errors.New("damaged embedding size")
	}
	r.vector = make(embeddings.Embedding, dimensions)
	if _, err := binary.Decode(blob, binary.LittleEndian, r.vector); err != nil {
		return err
	}
	var norm float64
	for _, value := range r.vector {
		norm += float64(value) * float64(value)
	}
	if !(norm > 0) || math.IsInf(norm, 0) {
		return errors.New("damaged embedding values")
	}
	return nil
}

// removeDatabase deletes a closed SQLite database, its sidecars first so that
// none is ever replayed into another database at the same path.
func removeDatabase(path string) error {
	return removeFiles(path+"-wal", path+"-shm", path+"-journal", path)
}

func removeFiles(paths ...string) error {
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}
