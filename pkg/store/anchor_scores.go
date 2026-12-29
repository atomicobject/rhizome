package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

type AnchorScore struct {
	AnchorID string
	PageRank float64
	Updated  int64
}

type AnchorScoresState struct {
	Count        int
	MaxUpdatedAt int64
}

func (s *Store) ReplaceAnchorScores(ctx context.Context, scores []AnchorScore) error {
	ctx = indexingperf.WithOp(ctx, "graph.replace_anchor_scores")
	if err := ctx.Err(); err != nil {
		return err
	}
	values := make([][]any, 0, len(scores))
	for _, sc := range scores {
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.TrimSpace(sc.AnchorID) == "" {
			continue
		}
		values = append(values, []any{sc.AnchorID, sc.PageRank, sc.Updated})
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM graph_anchor_scores`); err != nil {
			return err
		}
		return execValuesBatch(ctx, tx, `
			INSERT OR REPLACE INTO graph_anchor_scores (anchor_id, pagerank, updated_at)
			VALUES
		`, values, 3, "")
	})
}

func (s *Store) AnchorScoresByIDs(ctx context.Context, anchorIDs []string) (map[string]float64, error) {
	ids := normalizeNonEmptyStrings(anchorIDs)
	if len(ids) == 0 {
		return map[string]float64{}, nil
	}
	out := make(map[string]float64, len(ids))
	err := queryPathBatches(ctx, s.db, ids, `
		SELECT anchor_id, pagerank
		FROM graph_anchor_scores
		WHERE anchor_id IN (%s)
	`, func(rows *sql.Rows) error {
		var id string
		var pr float64
		if err := rows.Scan(&id, &pr); err != nil {
			return err
		}
		out[id] = pr
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) AnchorScoresSummary(ctx context.Context) (AnchorScoresState, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(MAX(updated_at), 0)
		FROM graph_anchor_scores
	`)
	var state AnchorScoresState
	if err := row.Scan(&state.Count, &state.MaxUpdatedAt); err != nil {
		return AnchorScoresState{}, err
	}
	return state, nil
}

// CodePageRankByPaths returns the max anchor PageRank per code path.
func (s *Store) CodePageRankByPaths(ctx context.Context, paths []string) (map[string]float64, error) {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return map[string]float64{}, nil
	}

	out := make(map[string]float64, len(paths))
	err := queryPathBatches(ctx, s.db, paths, `
		SELECT a.path, MAX(COALESCE(s.pagerank, 0)) AS pr
		FROM intel_code_anchors a
		LEFT JOIN graph_anchor_scores s ON s.anchor_id = a.anchor_id
		WHERE a.path IN (%s)
		GROUP BY a.path
	`, func(rows *sql.Rows) error {
		var path string
		var pr float64
		if err := rows.Scan(&path, &pr); err != nil {
			return err
		}
		out[path] = pr
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
