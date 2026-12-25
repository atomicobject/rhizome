package indexstore

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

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
	// Unread is the first error that hid vectors of the old database, or nil.
	// One that is not damage takes the place of one that is.
	Unread error
	// SetAside is where the old database is now, when Unread is not damage.
	SetAside string
}

// Clobber replaces the index database at path, which no process may have open,
// with one that holds only its embedding vectors, or removes it when there are
// none. The vectors cost money, and depend only on the text, provider, model and
// dimensions they are keyed by, so every other table can be rebuilt around them.
// discardEmbeddings drops them too. codeDimensions is the vector size in use for
// code, or zero when unknown: the code cache serves one size.
//
// The old database may be damaged, from another schema version or not a
// database at all. Whatever cannot be read is reported in Salvage and never
// fails the call. When something other than damage kept it from being read, such
// as its permissions, it may still hold vectors, so it is set aside instead of
// removed. An error means the vectors could not be written, the old database is
// in use, or ctx ended; no vector is lost then.
//
// The vectors are complete in a second file before the old one is touched, and
// one rename swaps them. A call that stopped earlier leaves that file, and the
// next call adds to it.
func Clobber(ctx context.Context, path string, codeDimensions int, discardEmbeddings bool) (Salvage, error) {
	next := path + rebuildSuffix
	var salvage Salvage
	if !discardEmbeddings && (fileExists(path) || fileExists(next)) {
		var err error
		salvage, err = salvageEmbeddings(ctx, path, next, codeDimensions)
		if sqliteutil.IsCorruptError(err) || semdb.IsSchemaIncompatibleError(err) {
			// Damage to the old database is tolerated, so this is what an
			// interrupted call left.
			if err = removeDatabase(next); err == nil {
				salvage, err = salvageEmbeddings(ctx, path, next, codeDimensions)
			}
		}
		if err != nil {
			return salvage, fmt.Errorf("copy embeddings to %s: %w", next, err)
		}
	}
	if err := removeFiles(next + ".init.lock"); err != nil {
		return salvage, err
	}
	if salvage.Unread != nil && !isDamage(salvage.Unread) {
		var err error
		if salvage.SetAside, err = setAside(path); err != nil {
			return salvage, err
		}
		if err = removeDatabase(path); err != nil {
			return salvage, err
		}
	}
	if salvage.Kept == 0 {
		return salvage, errors.Join(removeDatabase(next), removeDatabase(path))
	}
	// Folding the WAL in, where the old database still can, keeps it whole up
	// to the rename. A WAL left beside the new database would be replayed into it.
	if old, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(path, sqliteutil.DSNOptions{ExistingWrite: true, NoBusyWait: true}), sqliteutil.Options{MaxOpenConns: 1}); err == nil {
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
func salvageEmbeddings(ctx context.Context, oldPath, newPath string, codeDimensions int) (Salvage, error) {
	store, err := semdb.OpenWithOptions(newPath, semdb.OpenOptions{Context: ctx})
	if err != nil {
		return Salvage{}, err
	}
	salvage, err := salvageInto(ctx, store, oldPath, codeDimensions)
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

func salvageInto(ctx context.Context, store *semdb.Store, oldPath string, codeDimensions int) (Salvage, error) {
	var salvage Salvage
	code, err := embsqlite.OpenCode(ctx, embsqlite.Borrowed(store.DB()), embsqlite.Options{Access: embsqlite.WriteIndex})
	if err != nil {
		return salvage, err
	}
	defer code.Close()
	if fileExists(oldPath) {
		if salvage.Unread, err = copyVectors(ctx, oldPath, store, code, codeDimensions); err != nil {
			return salvage, err
		}
	}
	err = store.DB().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM intel_embedding_cache) + (SELECT COUNT(*) FROM code_embedding_cache)`).Scan(&salvage.Kept)
	return salvage, err
}

// vectorCache is a content cache a rebuild must not lose. Its columns are
// provider, model, dimensions, text hash and vector. Damage stops a scan where it
// lies, and the second order then reaches the rows behind it.
type vectorCache struct {
	table, columns, join string
	orders               [2]string
}

var (
	oldestFirst = [2]string{"ASC", "DESC"}
	newestFirst = [2]string{"DESC", "ASC"}
)

// The note and code caches name their provider and model once, in a metadata row.
const (
	keyedColumns   = "c.provider, c.model, c.dimensions, c.text_hash, c.vector"
	unkeyedColumns = "COALESCE(m.provider, ''), COALESCE(m.model, ''), c.dimensions, c.content_hash, c.embedding"
	codeMetadata   = "LEFT JOIN code_index_meta m ON m.id = 1"
)

// intelCaches are copied to the Intel cache, the most authoritative first. The
// metadata records a size of zero until the provider reports one.
var intelCaches = []vectorCache{
	{"intel_embedding_cache", keyedColumns, "", oldestFirst},
	{"ontology_embedding_cache", keyedColumns, "", oldestFirst}, // What interim builds called it.
	{"emb_embedding_cache", unkeyedColumns, "LEFT JOIN emb_index_meta m ON m.id = 1 AND COALESCE(m.dimensions, 0) IN (0, c.dimensions)", oldestFirst},
}

// codeCaches are copied to the code cache. The tables behind the first repeat its
// vectors, for a database that is older than the cache or lost it. A model change
// empties all three, so the metadata names the model of every row, whatever size it
// records.
var codeCaches = []vectorCache{
	{"code_embedding_cache", unkeyedColumns, codeMetadata, newestFirst},
	{"code_item_embeddings", unkeyedColumns, codeMetadata, newestFirst},
	{"code_chunk_embeddings", unkeyedColumns, codeMetadata, newestFirst},
}

// badRow is a row whose content shows that it cannot be used.
type badRow struct{ error }

// unexplained is a failed read that may be damage or may pass: sqlite-vec reports
// both under one code.
type unexplained struct{ error }

// isDamage reports an error caused by what the old database holds. Any other
// error may go away, and says nothing about the vectors it hid.
func isDamage(err error) bool {
	var row badRow
	return errors.As(err, &row) || sqliteutil.IsUnreadable(err)
}

// copyVectors copies the first vector it finds for each key from the database at
// path. unread is as in Salvage.
func copyVectors(ctx context.Context, path string, store *semdb.Store, code *embsqlite.CodeStore, codeDimensions int) (unread, err error) {
	// tolerate records what hid vectors, and passes on what must stop the copy.
	tolerate := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if sqliteutil.IsBusyOrLocked(err) {
			return err
		}
		if err != nil && (unread == nil || isDamage(unread) && !isDamage(err)) {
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

	source := 0
	copyRows := func(query string, write func([]vectorRow) error) (damage, err error) {
		rows, err := old.QueryContext(ctx, query)
		if err != nil {
			return nil, tolerate(err) // It fails to compile, whichever rows it asks for.
		}
		defer rows.Close()
		var batch []vectorRow
		for rows.Next() {
			row := vectorRow{source: source}
			if err := row.scan(rows.Scan); err != nil {
				if err := tolerate(badRow{err}); err != nil {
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
		damage = rows.Err()
		if sqliteutil.IsUnreadable(damage) && !sqliteutil.IsCorruptError(damage) {
			damage = unexplained{damage}
		}
		return damage, tolerate(damage)
	}
	type key struct {
		provider, model, hash string
		dimensions            int
	}
	copied := map[key]bool{}
	// A lookup without a size uses the size of its model's newest row.
	newest := map[[2]string]vectorRow{}
	writeIntel := func(rows []vectorRow) error {
		var entries []semdb.EmbeddingCacheEntry
		for _, row := range rows {
			id := [2]string{row.provider, row.model}
			if last, ok := newest[id]; !ok || row.source == last.source && row.rowid > last.rowid {
				newest[id] = row
			}
			k := key{row.provider, row.model, row.hash, len(row.vector)}
			if !copied[k] {
				copied[k] = true
				entries = append(entries, row.entry())
			}
		}
		return store.UpsertEmbeddingCache(ctx, entries)
	}
	copiedCode := map[string]bool{}
	writeCode := func(rows []vectorRow) error {
		if codeDimensions == 0 && len(rows) > 0 {
			codeDimensions = len(rows[0].vector) // The newest.
		}
		var vectors []embsqlite.CachedVector
		for _, row := range rows {
			if len(row.vector) != codeDimensions || copiedCode[row.hash] {
				continue
			}
			if len(copiedCode) == 0 {
				// One metadata row names the model and size of the whole code
				// cache. A leftover of another is reset, so two never mix.
				if err := code.ValidateOrInitMetadata(ctx, embeddings.IndexMetadata{Provider: row.provider, Model: row.model, Dimensions: codeDimensions}); err != nil {
					return err
				}
			}
			copiedCode[row.hash] = true
			vectors = append(vectors, embsqlite.CachedVector{Hash: row.hash, Vector: row.vector, Format: row.format})
		}
		return code.RestoreEmbeddingCache(ctx, vectors)
	}

	copyCache := func(cache vectorCache, write func([]vectorRow) error) error {
		source++
		var columns, formats, norms int
		if err := old.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(name = 'format'), 0), COALESCE(SUM(name = 'norm'), 0) FROM pragma_table_info(?)`, cache.table).Scan(&columns, &formats, &norms); err != nil {
			return tolerate(err)
		}
		if columns == 0 {
			return nil
		}
		format := "''" // Before caches recorded it.
		if formats > 0 {
			format = "c.format"
		}
		norm := "0"
		if norms > 0 {
			norm = "COALESCE(c.norm, 0)"
		}
		for _, order := range cache.orders {
			damage, err := copyRows(fmt.Sprintf(`SELECT %s, %s, %s, c.rowid FROM %s c %s ORDER BY c.rowid %s`, cache.columns, format, norm, cache.table, cache.join, order), write)
			if err != nil || damage == nil {
				return err
			}
		}
		return nil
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
	source++
	// One bad vector ends a scan, so the ids around it are read in smaller ranges.
	var copyPublished func(query string, first, last int64) error
	copyPublished = func(query string, first, last int64) error {
		damage, err := copyRows(fmt.Sprintf(`SELECT *, 0, 0 FROM (%s AND e.chunk_row_id BETWEEN %d AND %d)`, query, first, last), writeIntel)
		if err != nil || damage == nil || first >= last {
			return err
		}
		middle := first + (last-first)/2
		if err := copyPublished(query, first, middle); err != nil {
			return err
		}
		return copyPublished(query, middle+1, last)
	}
	for _, query := range published {
		var first, last sql.NullInt64
		err := old.QueryRowContext(ctx, `SELECT (SELECT MIN(chunk_row_id) FROM intel_embeddings), (SELECT MAX(chunk_row_id) FROM intel_embeddings)`).Scan(&first, &last)
		if err != nil {
			err = tolerate(err)
		} else {
			err = copyPublished(query, first.Int64, last.Int64)
		}
		if err != nil {
			return unread, err
		}
	}
	for _, row := range newest {
		if err := store.UpsertEmbeddingCache(ctx, []semdb.EmbeddingCacheEntry{row.entry()}); err != nil {
			return unread, err
		}
	}
	for i, cache := range codeCaches {
		if i == 1 && len(copiedCode) > 0 && unread == nil {
			break // The cache holds them all.
		}
		if err := copyCache(cache, writeCode); err != nil {
			return unread, err
		}
	}
	return unread, nil
}

type vectorRow struct {
	provider, model, hash, format string
	vector                        embeddings.Embedding
	// A higher rowid is newer among the rows of one source, and an earlier source
	// is more authoritative.
	source int
	rowid  int64
}

func (r *vectorRow) entry() semdb.EmbeddingCacheEntry {
	return semdb.EmbeddingCacheEntry{Provider: r.provider, Model: r.model, TextHash: r.hash, Vector: r.vector, Format: r.format}
}

// scan reads one row and rejects a key or vector the provider cannot have
// produced, or that no longer has the length recorded with it: zeroed pages and
// torn values survive SQLite's own checks. The Intel cache records no length, so
// changed values that still look like a vector go unnoticed there.
func (r *vectorRow) scan(scan func(...any) error) error {
	var dimensions int
	var blob []byte
	var recorded float64 // Zero when unknown.
	if err := scan(&r.provider, &r.model, &dimensions, &r.hash, &blob, &r.format, &recorded, &r.rowid); err != nil {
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
	if !(norm > 0) || math.IsInf(norm, 0) || recorded > 0 && math.Abs(math.Sqrt(norm)-recorded) > 1e-6*recorded {
		return errors.New("damaged embedding values")
	}
	return nil
}

// databaseSuffixes are the files of a SQLite database, its sidecars first so that
// none is ever replayed into another database at the same path.
var databaseSuffixes = []string{"-wal", "-shm", "-journal", ""}

// removeDatabase deletes a closed SQLite database.
func removeDatabase(path string) error {
	for _, suffix := range databaseSuffixes {
		if err := removeFiles(path + suffix); err != nil {
			return err
		}
	}
	return nil
}

// setAside puts a closed SQLite database at a new path, which it returns, and
// leaves the caller to remove what is still at path. Its WAL may hold vectors that
// the main file does not, so a call that stops early must not part the two. Links
// leave every file at path until the new one is whole.
func setAside(path string) (string, error) {
	aside := path + ".unread-" + time.Now().UTC().Format("20060102-150405.000000000")
	each := func(move func(from, to string) error) error {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if err := move(path+suffix, aside+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	if each(os.Link) == nil {
		return aside, nil
	}
	// shortcut: some file systems, and Linux for a file of another user, refuse
	// links. A process that dies between these renames leaves the WAL behind.
	return aside, errors.Join(removeDatabase(aside), each(os.Rename))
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
