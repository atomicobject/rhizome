package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

const (
	vecChunkDefaultSize       = 1024
	vecCompactMinDeadRows     = 1000
	vecCompactMinExcessChunks = 4
)

// VecCompactionStats summarizes sqlite-vec table inspection and compaction work.
type VecCompactionStats struct {
	TablesChecked    int
	TablesCompacted  int
	TablesDropped    int
	LiveRowsRetained int64
	DeadRowsRemoved  int64
	ChunksBefore     int64
	ChunksAfter      int64
}

type intelVecTableHealth struct {
	dims           int
	table          string
	physicalRows   int64
	liveRows       int64
	deadRows       int64
	chunkCount     int64
	allocatedSlots int64
	neededChunks   int64
}

type sqlQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// deleteIntelVecRowsByDimsTx removes vec0 rows using prepared scalar point
// deletes (`WHERE chunk_id = ?`) to avoid sqlite-vec v0.1.6's IN-subquery
// full shadow-table scan.
func deleteIntelVecRowsByDimsTx(ctx context.Context, tx *sql.Tx, byDims map[int][]int64) error {
	if len(byDims) == 0 {
		return nil
	}
	dimsList := make([]int, 0, len(byDims))
	for dims := range byDims {
		if dims > 0 && len(byDims[dims]) > 0 {
			dimsList = append(dimsList, dims)
		}
	}
	sort.Ints(dimsList)
	for _, dims := range dimsList {
		table := intelVecTableName(dims)
		exists, err := tableExistsQuery(ctx, tx, table)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		rowIDs := byDims[dims]
		sort.Slice(rowIDs, func(i, j int) bool { return rowIDs[i] < rowIDs[j] })
		rowIDs = slices.Compact(rowIDs)
		stmt, err := tx.PrepareContext(ctx, `DELETE FROM `+table+` WHERE chunk_id = ?`)
		if err != nil {
			return err
		}
		for _, rowID := range rowIDs {
			if _, err := stmt.ExecContext(ctx, rowID); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	return nil
}

// deleteIntelVecRowsQueryTx runs a query returning `(dimensions, chunk_row_id)`
// pairs and deletes all matching rows from their dimension-specific vec0 tables
// using prepared scalar deletes.
func deleteIntelVecRowsQueryTx(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	var byDims map[int][]int64
	for rows.Next() {
		var dims int
		var chunkRowID int64
		if err := rows.Scan(&dims, &chunkRowID); err != nil {
			_ = rows.Close()
			return err
		}
		if dims <= 0 {
			continue
		}
		if byDims == nil {
			byDims = make(map[int][]int64)
		}
		byDims[dims] = append(byDims[dims], chunkRowID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return deleteIntelVecRowsByDimsTx(ctx, tx, byDims)
}

// deleteIntelVecRowsForChunksTx looks up `(dimensions, chunk_row_id)` in
// `intel_embeddings` for the provided chunk row IDs and deletes their physical
// vec0 rows using prepared scalar deletes.
func deleteIntelVecRowsForChunksTx(ctx context.Context, tx *sql.Tx, chunkRowIDs []int64) error {
	if len(chunkRowIDs) == 0 {
		return nil
	}
	var byDims map[int][]int64
	for batch := range slices.Chunk(chunkRowIDs, 400) {
		holders := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			holders[i] = "?"
			args[i] = id
		}
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(
			`SELECT dimensions, chunk_row_id FROM intel_embeddings WHERE chunk_row_id IN (%s)`,
			strings.Join(holders, ","),
		), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var dims int
			var rowID int64
			if err := rows.Scan(&dims, &rowID); err != nil {
				_ = rows.Close()
				return err
			}
			if dims <= 0 {
				continue
			}
			if byDims == nil {
				byDims = make(map[int][]int64)
			}
			byDims[dims] = append(byDims[dims], rowID)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return deleteIntelVecRowsByDimsTx(ctx, tx, byDims)
}

func enumerateIntelVecTablesQuery(ctx context.Context, q sqlQueryer) ([]int, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT name
		FROM sqlite_master
		WHERE type = 'table'
		  AND name LIKE ?
		  AND UPPER(COALESCE(sql, '')) LIKE 'CREATE VIRTUAL TABLE%'
		ORDER BY name
	`, intelVecTablePrefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dimsList []int
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		suffix := strings.TrimPrefix(name, intelVecTablePrefix)
		if suffix == "" || suffix == name {
			continue
		}
		dims, err := strconv.Atoi(suffix)
		if err != nil || dims <= 0 || intelVecTableName(dims) != name {
			continue
		}
		dimsList = append(dimsList, dims)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Ints(dimsList)
	return dimsList, nil
}

func inspectIntelVecTableQuery(ctx context.Context, q sqlQueryer, dims int) (intelVecTableHealth, error) {
	table := intelVecTableName(dims)
	health := intelVecTableHealth{
		dims:  dims,
		table: table,
	}

	rowidsTable := table + "_rowids"
	hasRowids, err := tableExistsQuery(ctx, q, rowidsTable)
	if err != nil {
		return health, err
	}
	if hasRowids {
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+rowidsTable).Scan(&health.physicalRows); err != nil {
			return health, err
		}
	} else {
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&health.physicalRows); err != nil {
			return health, err
		}
	}

	chunksTable := table + "_chunks"
	hasChunks, err := tableExistsQuery(ctx, q, chunksTable)
	if err != nil {
		return health, err
	}
	if hasChunks {
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size), 0) FROM `+chunksTable).Scan(&health.chunkCount, &health.allocatedSlots); err != nil {
			return health, err
		}
	}

	rows, err := q.QueryContext(ctx, `
		SELECT c.owner_type, COUNT(*)
		FROM intel_embeddings e
		JOIN intel_chunks c ON c.id = e.chunk_row_id AND c.chunk_id = e.chunk_id
		WHERE e.dimensions = ?
		GROUP BY c.owner_type
	`, dims)
	if err != nil {
		return health, err
	}
	for rows.Next() {
		var ownerType string
		var cnt int64
		if err := rows.Scan(&ownerType, &cnt); err != nil {
			_ = rows.Close()
			return health, err
		}
		if cnt <= 0 {
			continue
		}
		health.liveRows += cnt
		health.neededChunks += (cnt + vecChunkDefaultSize - 1) / vecChunkDefaultSize
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return health, err
	}
	if err := rows.Close(); err != nil {
		return health, err
	}

	if health.physicalRows > health.liveRows {
		health.deadRows = health.physicalRows - health.liveRows
	}
	return health, nil
}

func vecTableNeedsCompaction(h intelVecTableHealth) bool {
	if h.liveRows == 0 {
		return h.chunkCount > 0 || h.physicalRows > 0
	}
	if h.deadRows >= vecCompactMinDeadRows && h.deadRows*4 > h.physicalRows {
		return true
	}
	excessChunks := h.chunkCount - h.neededChunks
	if h.allocatedSlots > h.liveRows*2 && excessChunks >= vecCompactMinExcessChunks {
		return true
	}
	return false
}

// NeedsIntelVecCompaction reports whether any intel_embeddings_vec_d* table
// holds substantial dead rows or excess allocated sqlite-vec chunk capacity.
func (s *Store) NeedsIntelVecCompaction(ctx context.Context) (bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	dimsList, err := enumerateIntelVecTablesQuery(ctx, tx)
	if err != nil {
		return false, err
	}
	for _, dims := range dimsList {
		health, err := inspectIntelVecTableQuery(ctx, tx, dims)
		if err != nil {
			return false, err
		}
		if vecTableNeedsCompaction(health) {
			return true, nil
		}
	}
	return false, nil
}

// CompactIntelVecTables transactionally compacts bloated intel_embeddings_vec_d*
// tables, dropping tables with zero live rows and preserving all live vectors.
func (s *Store) CompactIntelVecTables(ctx context.Context) (VecCompactionStats, error) {
	ctx = indexingperf.WithOp(ctx, "intel.compact_vec_tables")
	var stats VecCompactionStats
	var mutated bool
	err := s.withEmbeddingWriteTx(ctx, func(tx *sql.Tx) error {
		var txErr error
		stats, mutated, txErr = compactIntelVecTablesTx(ctx, tx)
		return txErr
	})
	if err != nil {
		return VecCompactionStats{}, err
	}
	if mutated {
		s.clearVecReadyCache()
		// Dropping/recreating virtual tables increments SQLite's schema_version
		// cookie; refresh the warm schema proof so managed readers stay valid.
		if err := s.withWrite(ctx, func(ctx context.Context, _ *sql.DB) error {
			return s.ensureSchemaVersion(ctx, currentSchemaVersion)
		}); err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func (s *Store) clearVecReadyCache() {
	s.vecReady.Range(func(key, _ any) bool {
		s.vecReady.Delete(key)
		return true
	})
}

func compactIntelVecTablesTx(ctx context.Context, tx *sql.Tx) (VecCompactionStats, bool, error) {
	var stats VecCompactionStats
	mutated := false

	dimsList, err := enumerateIntelVecTablesQuery(ctx, tx)
	if err != nil {
		return stats, false, err
	}
	stats.TablesChecked = len(dimsList)

	for _, dims := range dimsList {
		health, err := inspectIntelVecTableQuery(ctx, tx, dims)
		if err != nil {
			return stats, false, err
		}
		if !vecTableNeedsCompaction(health) {
			continue
		}
		table := health.table
		if health.liveRows == 0 {
			var metaCount int64
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embeddings WHERE dimensions = ?`, dims).Scan(&metaCount); err != nil {
				return stats, false, err
			}
			if metaCount > 0 {
				return stats, false, fmt.Errorf("compact %s: refusing to drop table with %d metadata rows", table, metaCount)
			}
			if _, err := tx.ExecContext(ctx, `DROP TABLE `+table); err != nil {
				return stats, false, fmt.Errorf("drop empty vec table %s: %w", table, err)
			}
			stats.TablesDropped++
			stats.DeadRowsRemoved += health.physicalRows
			stats.ChunksBefore += health.chunkCount
			mutated = true
			continue
		}

		staging := table + "_compact_stage"
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+staging); err != nil {
			return stats, false, err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE `+staging+` (chunk_id INTEGER PRIMARY KEY, owner_type TEXT NOT NULL, embedding BLOB NOT NULL) STRICT`); err != nil {
			return stats, false, err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
			INSERT INTO %s(chunk_id, owner_type, embedding)
			SELECT c.id, c.owner_type, v.embedding
			FROM intel_embeddings e
			JOIN intel_chunks c ON c.id = e.chunk_row_id AND c.chunk_id = e.chunk_id
			JOIN %s v ON v.chunk_id = c.id
			WHERE e.dimensions = ?
		`, staging, table), dims); err != nil {
			return stats, false, fmt.Errorf("stage live vectors for %s: %w", table, err)
		}

		var stagedCount int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+staging).Scan(&stagedCount); err != nil {
			return stats, false, err
		}
		if stagedCount != health.liveRows {
			_, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+staging)
			return stats, false, fmt.Errorf("compact %s: staged %d live vectors, expected %d; aborting without drop", table, stagedCount, health.liveRows)
		}

		if _, err := tx.ExecContext(ctx, `DROP TABLE `+table); err != nil {
			return stats, false, fmt.Errorf("drop vec table %s: %w", table, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, owner_type text partition key, embedding float[%d] distance_metric=cosine)`,
			table, dims,
		)); err != nil {
			return stats, false, fmt.Errorf("recreate vec table %s: %w", table, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`INSERT INTO %s(chunk_id, owner_type, embedding) SELECT chunk_id, owner_type, embedding FROM %s`,
			table, staging,
		)); err != nil {
			return stats, false, fmt.Errorf("repopulate vec table %s: %w", table, err)
		}

		var finalCount int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&finalCount); err != nil {
			return stats, false, err
		}
		if finalCount != health.liveRows {
			return stats, false, fmt.Errorf("compact %s: repopulated %d rows, expected %d", table, finalCount, health.liveRows)
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE `+staging); err != nil {
			return stats, false, err
		}

		var chunksAfter int64
		chunksTable := table + "_chunks"
		hasChunks, err := tableExistsQuery(ctx, tx, chunksTable)
		if err != nil {
			return stats, false, err
		}
		if hasChunks {
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+chunksTable).Scan(&chunksAfter); err != nil {
				return stats, false, err
			}
		}

		stats.TablesCompacted++
		stats.LiveRowsRetained += health.liveRows
		stats.DeadRowsRemoved += health.deadRows
		stats.ChunksBefore += health.chunkCount
		stats.ChunksAfter += chunksAfter
		mutated = true
	}

	if mutated {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO index_metadata(key, value) VALUES (?, '1')
			ON CONFLICT(key) DO UPDATE SET value = CAST(value AS INTEGER) + 1
		`, searchEmbeddingGenerationKey); err != nil {
			return stats, false, fmt.Errorf("advance search embedding generation after vec compaction: %w", err)
		}
	}

	return stats, mutated, nil
}
