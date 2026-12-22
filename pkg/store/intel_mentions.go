package store

import (
	"context"
	"database/sql"
	"errors"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

func insertIntelMentionsTx(ctx context.Context, tx *sql.Tx, stmts *intelDocInsertStmts, mentions []codeanchor.IntelEdge, sectionRowIDs map[string]int64) error {
	for _, e := range mentions {
		srcRowID, ok := sectionRowIDs[e.SrcID]
		if !ok {
			var err error
			srcRowID, err = lookupIntelSectionRowIDTx(ctx, tx, e.SrcID)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			sectionRowIDs[e.SrcID] = srcRowID
		}
		dstRef, err := lookupIntelOwnerRefTx(ctx, tx, e.DstID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if srcRowID <= 0 || dstRef.rowID <= 0 {
			continue
		}
		if _, err := stmts.edge.ExecContext(ctx, "doc_section", srcRowID, dstRef.ownerType, dstRef.rowID, e.Kind, e.MetaJSON); err != nil {
			return err
		}
	}
	return nil
}

// AddIntelMentions adds note-to-code mention edges whose note section and code
// anchor are both stored, and skips the rest. Existing edges are kept.
func (s *Store) AddIntelMentions(ctx context.Context, mentions []codeanchor.IntelEdge) error {
	if len(mentions) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.add_mentions")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		stmts, err := s.prepareIntelDocInsertStmts(ctx, tx)
		if err != nil {
			return err
		}
		defer stmts.section.Close()
		defer stmts.edge.Close()
		return insertIntelMentionsTx(ctx, tx, stmts, mentions, map[string]int64{})
	})
}
