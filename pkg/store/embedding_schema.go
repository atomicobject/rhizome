package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

func (s *Store) requireIntelVecPrimary(ctx context.Context) error {
	hasEmbeddingBlob, err := s.tableHasColumn(ctx, "intel_embeddings", "embedding")
	if err != nil {
		return err
	}
	if hasEmbeddingBlob {
		return errors.New("legacy intel_embeddings schema detected; run `rzm index` to migrate embeddings to sqlite-vec")
	}
	return nil
}

func sqliteSchemaVersionQuery(ctx context.Context, q sqlQueryer) (int64, error) {
	var ver int64
	if err := q.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&ver); err != nil {
		return 0, err
	}
	return ver, nil
}

func (s *Store) hasVecReadyForSchemaVer(schemaVer int64, dims int) bool {
	s.vecReadyMu.Lock()
	defer s.vecReadyMu.Unlock()
	if s.vecReady == nil || s.vecReadySchemaVer != schemaVer {
		if schemaVer > s.vecReadySchemaVer {
			s.vecReady = nil
			s.vecReadySchemaVer = schemaVer
		}
		return false
	}
	_, ok := s.vecReady[dims]
	return ok
}

func (s *Store) markVecTableReady(schemaVer int64, dimsList ...int) {
	if len(dimsList) == 0 || schemaVer <= 0 {
		return
	}
	s.vecReadyMu.Lock()
	defer s.vecReadyMu.Unlock()
	if schemaVer < s.vecReadySchemaVer {
		return
	}
	if s.vecReady == nil || s.vecReadySchemaVer != schemaVer {
		s.vecReady = make(map[int]struct{}, len(dimsList))
		s.vecReadySchemaVer = schemaVer
	}
	for _, dims := range dimsList {
		if dims > 0 {
			s.vecReady[dims] = struct{}{}
		}
	}
}

func (s *Store) clearVecReadyCache() {
	s.vecReadyMu.Lock()
	s.vecReady = nil
	s.vecReadySchemaVer = 0
	s.vecReadyMu.Unlock()
}

func (s *Store) ensureIntelVecMirror(ctx context.Context, dims int) error {
	if dims <= 0 {
		return fmt.Errorf("invalid vec dimensions: %d", dims)
	}
	// Mark vector schema work observable even when the existing table makes the
	// correct query path a zero-statement read.
	indexingperf.MarkCountAvailable(ctx, indexingperf.AgentStartOpSchemaStatements)

	schemaVer, err := sqliteSchemaVersionQuery(ctx, s.db)
	if err != nil {
		return err
	}
	if s.hasVecReadyForSchemaVer(schemaVer, dims) {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.ensure_vec_mirror")
	table := intelVecTableName(dims)

	// Probe table existence, owner partition readiness, and schema_version in one
	// read-only snapshot so the cached version is guaranteed to match a valid table.
	snapTx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	snapVer, snapErr := sqliteSchemaVersionQuery(ctx, snapTx)
	var exists bool
	var hasOwnerPartition bool
	if snapErr == nil {
		exists, hasOwnerPartition, snapErr = inspectIntelVecTableSchemaQuery(ctx, snapTx, table)
	}
	_ = snapTx.Rollback()
	if snapErr != nil {
		return snapErr
	}
	if exists {
		if !hasOwnerPartition {
			return intelSchemaDrift("vector table %s is missing owner_type partition", table)
		}
		s.markVecTableReady(snapVer, dims)
		return nil
	}
	if s.readOnly {
		return fmt.Errorf("indexed vector table for %d dimensions is missing; run `rzm index`, or `rzm index --rebuild --discard-embeddings` if the configured dimensions changed", dims)
	}

	var createdVer int64
	if err := s.withWrite(ctx, func(ctx context.Context, db *sql.DB) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		exists, hasOwnerPartition, err := inspectIntelVecTableSchemaQuery(ctx, tx, table)
		if err != nil {
			return err
		}
		if exists {
			if !hasOwnerPartition {
				return intelSchemaDrift("vector table %s is missing owner_type partition", table)
			}
		} else if err := createIntelVecTable(ctx, tx, dims); err != nil {
			return err
		}
		createdVer, err = sqliteSchemaVersionQuery(ctx, tx)
		if err != nil {
			return err
		}
		return tx.Commit()
	}); err != nil {
		return err
	}
	s.markVecTableReady(createdVer, dims)
	return nil
}

func isMissingIntelVecTableErr(err error, dims int) bool {
	if err == nil || dims <= 0 {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such table") && strings.Contains(msg, strings.ToLower(intelVecTableName(dims)))
}
