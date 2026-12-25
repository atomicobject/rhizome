package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
)

const (
	MetaKeyGraphScoreReuseState = "graph_score_reuse_state"
	GraphScoreReuseVersion      = 2 // Deterministic HITS accumulation order.
)

// GraphScoreReuseState caches the verified note-only graph score input digest
// and the GraphWebFingerprint observed right after score publication.
type GraphScoreReuseState struct {
	Version       int               `json:"version"`
	Digest        string            `json:"digest"`
	PostWebFP     string            `json:"post_web_fp"`
	VerifiedNotes NoteMetadataState `json:"verified_notes"`
}

// NoteOnlyGraphScoreDigestOptions binds batch controls into the input digest.
type NoteOnlyGraphScoreDigestOptions struct {
	ScopeConfigHash, ParserConfigHash, IndexerVersion, NoteIndexerVersion string
}

const noteOnlyGraphScoreEligibleSQL = `SELECT CASE WHEN
		COALESCE((SELECT ready != 0 AND loaded_at > 0 FROM note_metadata_state ORDER BY loaded_at DESC LIMIT 1), 0)
		AND NOT EXISTS (SELECT 1 FROM files)
		AND NOT EXISTS (SELECT 1 FROM intel_code_anchors)
		AND NOT EXISTS (SELECT 1 FROM doc_links WHERE src_type = 'code')
		AND NOT EXISTS (SELECT 1 FROM intel_edges)
		AND NOT EXISTS (SELECT 1 FROM ontology_nodes)
		AND NOT EXISTS (SELECT 1 FROM ontology_edges)
		AND NOT EXISTS (SELECT 1 FROM ontology_note_types)
		AND NOT EXISTS (SELECT 1 FROM ontology_schema_state WHERE ready != 0 OR loaded_at != 0 OR trim(schema_hash) != '')
		AND NOT EXISTS (SELECT 1 FROM graph_anchor_scores)
		THEN NOT EXISTS (SELECT 1 FROM graph_doc_scores WHERE doc_type != 'note')
		AND NOT EXISTS (
			SELECT 1 FROM notes n LEFT JOIN note_projection_state p ON p.note_id = n.id
			WHERE n.indexed_at <= 0
			   OR p.note_id IS NULL OR p.status != 'current' OR p.source_content_hash = '' OR p.source_content_hash != n.content_hash
		) ELSE 0 END`

// ComputeDocScores consumes the current note set, distinct section roots and
// edges. The edge primary key fixes multiplicity at one per (src, dst, kind).
// Include every kind conservatively and hash the exact SQLite REAL value.
var noteOnlyGraphScoreDigestQueries = []string{
	`SELECT n.path, '', json_array(n.format_id, n.indexer_version, p.provider_version, p.projection_version), 1
	 FROM notes n JOIN note_projection_state p ON p.note_id = n.id ORDER BY n.path`,
	`SELECT path, '', '', 1 FROM intel_doc_sections GROUP BY path ORDER BY path`,
	`SELECT src_path, dst_path, kind, confidence_score FROM graph_doc_edges ORDER BY src_path, dst_path, kind`,
}

func canonicalGraphPath(p string) bool {
	rel, err := paths.CleanRelPath(p)
	return err == nil && rel != "" && rel.String() == p
}

func (s *Store) GetGraphScoreReuseState(ctx context.Context) (GraphScoreReuseState, bool, error) {
	raw, ok, err := s.GetMetadata(ctx, MetaKeyGraphScoreReuseState)
	if err != nil || !ok {
		return GraphScoreReuseState{}, false, err
	}
	var state GraphScoreReuseState
	if json.Unmarshal([]byte(raw), &state) != nil || state.Version != GraphScoreReuseVersion || state.Digest == "" || state.PostWebFP == "" {
		return GraphScoreReuseState{}, false, nil
	}
	return state, true, nil
}

// ReusedGraphScoresMatch checks the publication itself. Restored rows keep
// their original timestamps, which can predate the metadata they now cover.
func (s *Store) ReusedGraphScoresMatch(ctx context.Context, notes NoteMetadataState) (bool, error) {
	state, ok, err := s.GetGraphScoreReuseState(ctx)
	if err != nil || !ok || !notes.Ready || notes != state.VerifiedNotes {
		return false, err
	}
	revision, err := s.GraphWebFingerprint(ctx)
	return revision == state.PostWebFP, err
}

func (s *Store) ClearGraphScoreReuseState(ctx context.Context) error {
	return s.withWrite(indexingperf.WithOp(ctx, "graph.clear_score_reuse_state"), func(ctx context.Context, db *sql.DB) error {
		_, err := db.ExecContext(ctx, `DELETE FROM index_metadata WHERE key = ?`, MetaKeyGraphScoreReuseState)
		return err
	})
}

func (s *Store) NoteOnlyGraphScoreEligible(ctx context.Context) (bool, error) {
	var ok int
	err := s.db.QueryRowContext(ctx, noteOnlyGraphScoreEligibleSQL).Scan(&ok)
	return ok != 0, err
}

// NoteOnlyGraphScoreDigest requires the exclusive indexing lease and drained
// writers. Bump GraphScoreReuseVersion if either score algorithm or its inputs change.
func (s *Store) NoteOnlyGraphScoreDigest(ctx context.Context, opts NoteOnlyGraphScoreDigestOptions) (string, bool, error) {
	eligible, err := s.NoteOnlyGraphScoreEligible(ctx)
	if err != nil || !eligible {
		return "", false, err
	}
	digest := sha256.New()
	if err := json.NewEncoder(digest).Encode(opts); err != nil {
		return "", false, err
	}
	for i, query := range noteOnlyGraphScoreDigestQueries {
		rows, err := s.db.QueryContext(ctx, query)
		if err != nil {
			return "", false, err
		}
		for rows.Next() {
			var src, dst, attrs string
			var weight float64
			if err := rows.Scan(&src, &dst, &attrs, &weight); err != nil {
				rows.Close()
				return "", false, err
			}
			if !canonicalGraphPath(src) || (dst != "" && !canonicalGraphPath(dst)) {
				rows.Close()
				return "", false, nil
			}
			fmt.Fprintf(digest, "%d:%d:%s%d:%s%d:%s:%x\n", i, len(src), src, len(dst), dst, len(attrs), attrs, math.Float64bits(weight))
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return "", false, err
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), true, nil
}

// RecordGraphScoreReuseState restores missing saved note scores without
// overwriting existing rows, then records digest with the resulting web revision.
func (s *Store) RecordGraphScoreReuseState(ctx context.Context, digest string, restore []GraphDocScore) error {
	if digest == "" {
		return fmt.Errorf("missing graph score digest")
	}
	values := make([][]any, 0, len(restore))
	for _, sc := range restore {
		if strings.TrimSpace(sc.DocPath) == "" || sc.DocType != "note" {
			return fmt.Errorf("graph_score_reuse: invalid saved score %q (%q)", sc.DocPath, sc.DocType)
		}
		values = append(values, []any{sc.DocPath, sc.DocType, sc.Hub, sc.Authority, sc.Community, sc.Inbound, sc.Outbound, sc.UpdatedAt})
	}
	return s.withWriteTx(indexingperf.WithOp(ctx, "graph.record_score_reuse_state"), func(tx *sql.Tx) error {
		if err := execValuesBatch(ctx, tx, `INSERT INTO graph_doc_scores (doc_path, doc_type, hub, authority, community, inbound, outbound, updated_at) VALUES `, values, 8, ` ON CONFLICT(doc_path) DO NOTHING`); err != nil {
			return err
		}
		var incarnation string
		var revision int64
		if err := tx.QueryRowContext(ctx, `SELECT incarnation, revision FROM graph_web_revision WHERE id = 1`).Scan(&incarnation, &revision); err != nil {
			return err
		}
		var verified NoteMetadataState
		if len(restore) > 0 {
			var err error
			verified, err = currentNoteMetadataStateTx(ctx, tx)
			if err != nil {
				return err
			}
		}
		payload, err := json.Marshal(GraphScoreReuseState{
			VerifiedNotes: verified,
			Version:       GraphScoreReuseVersion,
			Digest:        digest,
			PostWebFP:     fmt.Sprintf("%s:%d", incarnation, revision),
		})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO index_metadata(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, MetaKeyGraphScoreReuseState, string(payload))
		return err
	})
}
