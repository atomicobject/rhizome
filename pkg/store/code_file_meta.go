package store

import (
	"context"
	"database/sql"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"strings"
)

// UpsertFileMeta updates per-file index metadata without touching symbol rows.
// Used to avoid wiping previously indexed data on transient parse failures/timeouts.
func (s *Store) UpsertFileMeta(ctx context.Context, meta codeanchor.FileMeta) error {
	if strings.TrimSpace(meta.Path) == "" {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.upsert_file_meta")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return s.upsertFileMetasBatchTx(ctx, tx, []codeanchor.FileMeta{meta})
	})
}
