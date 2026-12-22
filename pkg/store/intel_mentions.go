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

// ReplaceIntelMentions replaces the code mentions of each note, given as its
// path and mentions, and leaves its sections as they are. A mention whose
// section or code anchor is not stored is skipped.
func (s *Store) ReplaceIntelMentions(ctx context.Context, notes []codeanchor.IntelDocReplace) error {
	if len(notes) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.replace_mentions")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		stmts, err := s.prepareIntelDocInsertStmts(ctx, tx)
		if err != nil {
			return err
		}
		defer stmts.section.Close()
		defer stmts.edge.Close()
		for _, note := range notes {
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM intel_edges
				WHERE src_type = 'doc_section' AND kind = 'mentions'
					AND src_row_id IN (SELECT id FROM intel_doc_sections WHERE path = ?)
			`, note.Path); err != nil {
				return err
			}
			if err := insertIntelMentionsTx(ctx, tx, stmts, note.Mentions, map[string]int64{}); err != nil {
				return err
			}
		}
		return nil
	})
}
