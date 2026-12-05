package indexcore

import (
	"context"
	"fmt"
	"strings"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
)

// RecordDirectSaveDerivedDebt marks and activates path-scoped derived tickets
// (notes and ontology per affected path, plus global graph and code scope) for
// note changes published directly outside indexcore.Publish (such as live
// validation projection). Callers must hold the vault's index lock across the
// projection writes and this call.
func RecordDirectSaveDerivedDebt(ctx context.Context, lease *indexlock.Lease, vaultRoot string, store *sqlite.Store, changedPaths, deletedPaths []string) ([]anchors.DerivedWork, error) {
	if err := lease.Validate(vaultRoot); err != nil {
		return nil, fmt.Errorf("direct-save derived debt lease: %w", err)
	}
	if store == nil {
		return nil, fmt.Errorf("direct-save derived debt store is required")
	}
	rawPaths := mergePaths(changedPaths, deletedPaths)
	if len(rawPaths) == 0 {
		return nil, nil
	}
	cleaned := make([]string, 0, len(rawPaths))
	for _, raw := range rawPaths {
		rel, err := paths.CleanRelPath(raw)
		if err != nil || rel == "" {
			return nil, fmt.Errorf("direct-save derived path is not canonical: %q", raw)
		}
		cleaned = append(cleaned, rel.String())
	}
	scopes := make([]anchors.DerivedScope, 0, 2+2*len(cleaned))
	scopes = append(scopes,
		anchors.DerivedScope{Kind: anchors.DerivedGraph},
		anchors.DerivedScope{Kind: anchors.DerivedCode},
	)
	for _, p := range cleaned {
		scopes = append(scopes,
			anchors.DerivedScope{Kind: anchors.DerivedNotes, Path: p},
			anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p},
		)
	}
	work, err := store.MarkDerivedDirty(ctx, scopes)
	if err != nil {
		return nil, fmt.Errorf("mark direct-save derived debt: %w", err)
	}
	if err := store.ActivateDerivedWork(ctx, work); err != nil {
		return nil, fmt.Errorf("activate direct-save derived debt: %w", err)
	}
	sortDerived(work)
	return work, nil
}

// orphanedDirectSaveNotePaths returns note paths whose durable artifacts remain
// after a direct save deleted their row from notes outside indexcore.Publish.
func orphanedDirectSaveNotePaths(ctx context.Context, store *sqlite.Store) ([]string, error) {
	rows, err := store.DB().QueryContext(ctx, `
		SELECT path FROM intel_doc_sections WHERE path NOT IN (SELECT path FROM notes)
		UNION
		SELECT note_path FROM ontology_node_embedding_state WHERE note_path NOT IN (SELECT path FROM notes)
		UNION
		SELECT src_path FROM doc_links WHERE src_type = 'note' AND src_path NOT IN (SELECT path FROM notes)
		UNION
		SELECT doc_path FROM graph_doc_scores WHERE doc_type = 'note' AND doc_path NOT IN (SELECT path FROM notes)
		ORDER BY 1
	`)
	if err != nil {
		return nil, fmt.Errorf("load orphaned direct-save note paths: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		clean, err := paths.CleanNotePath(raw)
		if err != nil || clean.String() != raw {
			continue
		}
		out = append(out, raw)
	}
	return out, rows.Err()
}

// staleOntologyEmbeddingPaths returns note paths whose persisted ontology
// embedding state records an older source_content_hash than notes.content_hash
// (for example after a post-apply anchor repair refreshed notes.indexer_version
// without running embeddings).
func staleOntologyEmbeddingPaths(ctx context.Context, store *sqlite.Store) (map[string]struct{}, error) {
	rows, err := store.DB().QueryContext(ctx, `
		SELECT DISTINCT s.note_path
		FROM ontology_node_embedding_state s
		JOIN notes n ON n.path = s.note_path
		WHERE COALESCE(s.source_content_hash, '') <> ''
		  AND COALESCE(n.content_hash, '') <> ''
		  AND s.source_content_hash <> n.content_hash
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]struct{}{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if p = strings.TrimSpace(p); p != "" {
			out[p] = struct{}{}
		}
	}
	return out, rows.Err()
}

// loadReadyDerivedWork returns all currently ready derived tickets with their
// current kind epoch and revision without mutating derived_work rows (so retry
// attempt counts and backoff deadlines remain intact).
func loadReadyDerivedWork(ctx context.Context, store *sqlite.Store) ([]anchors.DerivedWork, error) {
	rows, err := store.DB().QueryContext(ctx, `
		SELECT w.kind, w.path, w.generation, w.attempt, w.retry_at, w.ready,
		       COALESCE(g.generation, 0), COALESCE(g.revision, 0)
		FROM derived_work w
		LEFT JOIN derived_work_epoch g ON g.kind = w.kind
		WHERE w.ready = 1
		ORDER BY w.kind, w.path
	`)
	if err != nil {
		return nil, fmt.Errorf("load ready derived work: %w", err)
	}
	defer rows.Close()
	var out []anchors.DerivedWork
	for rows.Next() {
		var w anchors.DerivedWork
		var retry int64
		if err := rows.Scan(&w.Kind, &w.Path, &w.Generation, &w.Attempt, &retry, &w.Ready, &w.Epoch, &w.Revision); err != nil {
			return nil, err
		}
		if retry != 0 {
			w.RetryAt = time.UnixMilli(retry)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func mergeReadyDerivedWork(ctx context.Context, store *sqlite.Store, activated []anchors.DerivedWork) ([]anchors.DerivedWork, error) {
	ready, err := loadReadyDerivedWork(ctx, store)
	if err != nil {
		return nil, err
	}
	if len(ready) == 0 {
		return activated, nil
	}
	byScope := make(map[anchors.DerivedScope]anchors.DerivedWork, len(activated)+len(ready))
	for _, w := range activated {
		byScope[w.DerivedScope] = w
	}
	for _, w := range ready {
		if _, exists := byScope[w.DerivedScope]; !exists {
			byScope[w.DerivedScope] = w
		}
	}
	merged := make([]anchors.DerivedWork, 0, len(byScope))
	for _, w := range byScope {
		merged = append(merged, w)
	}
	sortDerived(merged)
	return merged, nil
}
