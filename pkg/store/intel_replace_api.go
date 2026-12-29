package store

import (
	"context"
	"database/sql"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

// ReplaceIntelDocSections replaces all intel doc sections + mention edges for a note path.
func (s *Store) ReplaceIntelDocSections(ctx context.Context, path string, sections []codeanchor.IntelDocSection, mentions []codeanchor.IntelEdge, ftsRows []codeanchor.IntelFTSRow) error {
	return s.ReplaceIntelDocSectionsBatch(ctx, []codeanchor.IntelDocReplace{{
		Path:     path,
		Sections: sections,
		Mentions: mentions,
		FTSRows:  ftsRows,
	}})
}

// ReplaceIntelDocSectionsBatch replaces intel doc sections for multiple notes in a single transaction.
func (s *Store) ReplaceIntelDocSectionsBatch(ctx context.Context, reps []codeanchor.IntelDocReplace) error {
	ctx = indexingperf.WithOp(ctx, "intel.replace_doc_sections")
	if len(reps) == 0 {
		return nil
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		stmts, err := s.prepareIntelDocInsertStmts(ctx, tx)
		if err != nil {
			return err
		}
		defer stmts.section.Close()
		defer stmts.edge.Close()
		now := time.Now().Unix()
		var allFTS []codeanchor.IntelFTSRow
		for _, r := range reps {
			if err := s.replaceIntelDocSectionsTx(ctx, tx, stmts, r, now); err != nil {
				return err
			}
			if len(r.FTSRows) > 0 {
				allFTS = append(allFTS, r.FTSRows...)
			}
		}
		if err := s.upsertIntelFTSRowsTx(ctx, tx, allFTS); err != nil {
			return err
		}
		return nil
	})
}

// DeleteIntelByPath removes all intel data (anchors, sections, edges, FTS, rationale) for a given path.
func (s *Store) DeleteIntelByPath(ctx context.Context, path string) error {
	ctx = indexingperf.WithOp(ctx, "intel.delete_by_path")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := s.deleteIntelCodeByPathTx(ctx, tx, path); err != nil {
			return err
		}
		if err := s.deleteIntelDocSectionsByPathsTx(ctx, tx, []string{path}); err != nil {
			return err
		}
		if err := deleteDocLinksAndInputsBySrcPathTx(ctx, tx, path); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM code_ref_files WHERE path = ?`, normalizeCodeLookupPath(path)); err != nil {
			return err
		}
		if err := s.deleteRationaleByPathTx(ctx, tx, path); err != nil {
			return err
		}
		return deleteIntelReverseIndexByPathsTx(ctx, tx, `SELECT ?`, normalizeCodeLookupPath(path))
	})
}
