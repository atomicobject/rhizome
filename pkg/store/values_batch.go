package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexprogress"
)

// queryInBatches runs one query per batch of at most batchSize values so a
// caller-supplied list never exceeds SQLite's bound-variable limit. build
// receives the batch's placeholder list and values and returns the statement
// and its arguments. Callers merge rows across batches: deduplicate when one
// row can match two batches, and restore any ORDER BY or LIMIT the batches
// split.
func queryInBatches[T any](ctx context.Context, q noteMetadataQueryer, values []T, batchSize int, build func(holders string, batch []any) (string, []any), scan func(*sql.Rows) error) error {
	for chunk := range slices.Chunk(values, batchSize) {
		batch := make([]any, len(chunk))
		for i, value := range chunk {
			batch[i] = value
		}
		query, args := build(sqlPlaceholderList(len(chunk)), batch)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			if err := scan(rows); err != nil {
				_ = rows.Close()
				return err
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// queryPathBatches formats query's %s with each batch's placeholder list.
func queryPathBatches(ctx context.Context, queryer noteMetadataQueryer, paths []string, query string, scan func(*sql.Rows) error) error {
	return queryInBatches(ctx, queryer, paths, sqliteValuesBatchMaxParams, func(holders string, batch []any) (string, []any) {
		return fmt.Sprintf(query, holders), batch
	}, scan)
}

func execValuesBatch(ctx context.Context, tx *sql.Tx, prefix string, values [][]any, valuesPerRow int, suffix string) error {
	if len(values) == 0 {
		return nil
	}
	rowsPerBatch := sqliteValuesBatchMaxParams / valuesPerRow
	if rowsPerBatch < 1 {
		rowsPerBatch = 1
	}
	for start := 0; start < len(values); start += rowsPerBatch {
		end := start + rowsPerBatch
		if end > len(values) {
			end = len(values)
		}
		batch := values[start:end]
		args := make([]any, 0, len(batch)*valuesPerRow)
		var sql strings.Builder
		sql.WriteString(prefix)
		for i, row := range batch {
			if i > 0 {
				sql.WriteByte(',')
			}
			sql.WriteByte('(')
			for j := 0; j < valuesPerRow; j++ {
				if j > 0 {
					sql.WriteByte(',')
				}
				sql.WriteByte('?')
			}
			sql.WriteByte(')')
			args = append(args, row...)
		}
		sql.WriteString(suffix)
		if _, err := tx.ExecContext(ctx, sql.String(), args...); err != nil {
			return err
		}
	}
	return nil
}

// execRowsInValuesBatches converts and writes one statement-sized chunk of
// rows at a time, so a large input never holds every row's arguments at once.
// toArgs returns nil to skip a row. It returns the number of rows written.
func execRowsInValuesBatches[T any](ctx context.Context, tx *sql.Tx, prefix string, rows []T, valuesPerRow int, suffix string, toArgs func(T) []any) (int, error) {
	written := 0
	progress := indexprogress.CounterFrom(ctx)
	for chunk := range slices.Chunk(rows, max(1, sqliteValuesBatchMaxParams/valuesPerRow)) {
		values := make([][]any, 0, len(chunk))
		for _, row := range chunk {
			if args := toArgs(row); args != nil {
				values = append(values, args)
			}
		}
		if err := execValuesBatch(ctx, tx, prefix, values, valuesPerRow, suffix); err != nil {
			return written, err
		}
		written += len(values)
		progress.Add(len(chunk))
		if err := paceOntologyWrite(ctx); err != nil {
			return written, err
		}
	}
	return written, nil
}

func selectIDsByValues(ctx context.Context, tx *sql.Tx, tableName, idColumn, valueColumn string, values []string) (map[string]int64, error) {
	values = normalizeNonEmptyStrings(values)
	out := make(map[string]int64, len(values))
	if len(values) == 0 {
		return out, nil
	}
	rowsPerBatch := sqliteValuesBatchMaxParams
	for start := 0; start < len(values); start += rowsPerBatch {
		end := start + rowsPerBatch
		if end > len(values) {
			end = len(values)
		}
		batch := values[start:end]
		holders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT %s, %s FROM %s WHERE %s IN (%s)`, idColumn, valueColumn, tableName, valueColumn, holders), sliceAny(batch)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var value string
			if err := rows.Scan(&id, &value); err != nil {
				rows.Close()
				return nil, err
			}
			out[value] = id
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
