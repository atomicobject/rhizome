package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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
		s.vecReady = nil
		s.vecReadySchemaVer = schemaVer
		return false
	}
	_, ok := s.vecReady[dims]
	return ok
}

func (s *Store) markVecTableReady(schemaVer int64, dimsList ...int) {
	if len(dimsList) == 0 {
		return
	}
	s.vecReadyMu.Lock()
	defer s.vecReadyMu.Unlock()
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
	exists, err := s.tableExists(ctx, table)
	if err != nil {
		return err
	}
	if exists {
		s.markVecTableReady(schemaVer, dims)
		return nil
	}
	if s.readOnly {
		return fmt.Errorf("indexed vector table for %d dimensions is missing; run `rzm index`", dims)
	}

	if err := s.withWrite(ctx, func(ctx context.Context, db *sql.DB) error {
		return createIntelVecTable(ctx, db, dims)
	}); err != nil {
		return err
	}
	if postVer, err := sqliteSchemaVersionQuery(ctx, s.db); err == nil {
		s.markVecTableReady(postVer, dims)
	}
	return nil
}
