package indexcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
)

// WrapDirectSaveHandlers wraps live direct-save indexwriter handlers (such as
// live validation projection) so every structural mutation marks durable
// derived obligations (ready=0) before writing and activates them (ready=1)
// after the write succeeds, all under the caller's held index lock lease.
func WrapDirectSaveHandlers(handlers indexwriter.Handlers, lease *indexlock.Lease, vaultRoot string, store *sqlite.Store) indexwriter.Handlers {
	if store == nil {
		return handlers
	}
	if inner := handlers.ApplyNoteMetadataDelta; inner != nil {
		handlers.ApplyNoteMetadataDelta = func(ctx context.Context, delta sqlite.NoteMetadataDelta) error {
			pathsList := noteMetadataDeltaPaths(delta)
			return runDirectSaveWithDerivedDebt(ctx, lease, vaultRoot, store, notePathsDerivedScopes(pathsList), func(ctx context.Context) error {
				return inner(ctx, delta)
			})
		}
	}
	if inner := handlers.ApplyNoteIndexBatch; inner != nil {
		handlers.ApplyNoteIndexBatch = func(ctx context.Context, works []anchors.NoteIndexWork) error {
			raw := make([]string, 0, len(works))
			for _, w := range works {
				raw = append(raw, w.Path)
			}
			pathsList := canonicalDirectSavePaths(raw)
			return runDirectSaveWithDerivedDebt(ctx, lease, vaultRoot, store, notePathsDerivedScopes(pathsList), func(ctx context.Context) error {
				return inner(ctx, works)
			})
		}
	}
	if inner := handlers.ApplyOntologyDelta; inner != nil {
		handlers.ApplyOntologyDelta = func(ctx context.Context, delta sqlite.OntologyDelta) error {
			scopes, err := ontologyDeltaDerivedScopes(ctx, store, delta)
			if err != nil {
				return err
			}
			return runDirectSaveWithDerivedDebt(ctx, lease, vaultRoot, store, scopes, func(ctx context.Context) error {
				return inner(ctx, delta)
			})
		}
	}
	if inner := handlers.ApplyOntologyNodeReadModel; inner != nil {
		handlers.ApplyOntologyNodeReadModel = func(ctx context.Context, model readmodel.NodeReadModel) error {
			scopes := readModelDerivedScopes(model)
			return runDirectSaveWithDerivedDebt(ctx, lease, vaultRoot, store, scopes, func(ctx context.Context) error {
				return inner(ctx, model)
			})
		}
	}
	return handlers
}

func runDirectSaveWithDerivedDebt(ctx context.Context, lease *indexlock.Lease, vaultRoot string, store *sqlite.Store, scopes []anchors.DerivedScope, apply func(context.Context) error) error {
	if len(scopes) == 0 {
		return apply(ctx)
	}
	if err := lease.Validate(vaultRoot); err != nil {
		return fmt.Errorf("direct-save derived debt lease: %w", err)
	}
	work, err := store.MarkDerivedDirty(ctx, scopes)
	if err != nil {
		return fmt.Errorf("mark direct-save derived debt: %w", err)
	}
	applyErr := apply(ctx)
	activateErr := store.ActivateDerivedWork(context.WithoutCancel(ctx), work)
	if activateErr != nil {
		activateErr = fmt.Errorf("activate direct-save derived debt: %w", activateErr)
	}
	return errors.Join(applyErr, activateErr)
}

func canonicalDirectSavePaths(raw ...[]string) []string {
	merged := mergePaths(raw...)
	if len(merged) == 0 {
		return nil
	}
	out := make([]string, 0, len(merged))
	for _, p := range merged {
		rel, err := paths.CleanRelPath(p)
		if err != nil || rel == "" {
			continue
		}
		out = append(out, rel.String())
	}
	return out
}

func noteMetadataDeltaPaths(delta sqlite.NoteMetadataDelta) []string {
	notePaths := make([]string, 0, len(delta.Notes))
	for _, n := range delta.Notes {
		notePaths = append(notePaths, n.Path)
	}
	return canonicalDirectSavePaths(notePaths, delta.DeletedPaths)
}

func notePathsDerivedScopes(cleaned []string) []anchors.DerivedScope {
	if len(cleaned) == 0 {
		return nil
	}
	scopes := make([]anchors.DerivedScope, 0, 1+2*len(cleaned))
	scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
	for _, p := range cleaned {
		scopes = append(scopes,
			anchors.DerivedScope{Kind: anchors.DerivedNotes, Path: p},
			anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p},
		)
	}
	return scopes
}

func ontologyDeltaDerivedScopes(ctx context.Context, store *sqlite.Store, delta sqlite.OntologyDelta) ([]anchors.DerivedScope, error) {
	if delta.FullRebuild {
		hasContent := len(delta.ReadModels) > 0 || len(delta.NoteStates) > 0 || len(delta.NoteTypes) > 0 ||
			len(delta.Assessments) > 0 || delta.SchemaState != nil || delta.ReplaceTypePolicies
		if !hasContent {
			state, err := store.GetOntologySchemaState(ctx)
			if err != nil {
				return nil, fmt.Errorf("read ontology schema state for direct-save debt: %w", err)
			}
			if !state.Ready && state.LoadedAt == 0 && strings.TrimSpace(state.SchemaHash) == "" {
				return nil, nil
			}
		}
		return []anchors.DerivedScope{
			{Kind: anchors.DerivedGraph},
			{Kind: anchors.DerivedOntology},
		}, nil
	}
	var raw []string
	raw = append(raw, delta.DeletePaths...)
	raw = append(raw, delta.ReplacePaths...)
	raw = append(raw, delta.EdgeSources...)
	for _, row := range delta.NoteStates {
		raw = append(raw, row.NotePath)
	}
	for _, row := range delta.Assessments {
		raw = append(raw, row.NotePath)
	}
	for _, row := range delta.NoteTypes {
		raw = append(raw, row.NotePath)
	}
	for _, model := range delta.ReadModels {
		if model.FullReplace {
			return []anchors.DerivedScope{
				{Kind: anchors.DerivedGraph},
				{Kind: anchors.DerivedOntology},
			}, nil
		}
		raw = append(raw, model.NotePaths...)
		for _, node := range model.Nodes {
			raw = append(raw, node.NotePath)
		}
	}
	cleaned := canonicalDirectSavePaths(raw)
	if len(cleaned) == 0 {
		return nil, nil
	}
	scopes := make([]anchors.DerivedScope, 0, 1+len(cleaned))
	scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
	for _, p := range cleaned {
		scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p})
	}
	return scopes, nil
}

func readModelDerivedScopes(model readmodel.NodeReadModel) []anchors.DerivedScope {
	if model.FullReplace {
		return []anchors.DerivedScope{
			{Kind: anchors.DerivedGraph},
			{Kind: anchors.DerivedOntology},
		}
	}
	raw := make([]string, 0, len(model.NotePaths)+len(model.Nodes))
	raw = append(raw, model.NotePaths...)
	for _, node := range model.Nodes {
		raw = append(raw, node.NotePath)
	}
	cleaned := canonicalDirectSavePaths(raw)
	if len(cleaned) == 0 {
		return nil
	}
	scopes := make([]anchors.DerivedScope, 0, 1+len(cleaned))
	scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
	for _, p := range cleaned {
		scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p})
	}
	return scopes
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
		SELECT dst_path FROM doc_links WHERE src_type = 'code' AND dst_kind = 'note' AND dst_path NOT IN (SELECT path FROM notes)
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

// loadReadyDerivedWork returns currently ready derived tickets with their
// current kind epoch and revision without mutating derived_work rows (so retry
// attempt counts and backoff deadlines remain intact). It unconditionally
// excludes kinds that still have an unready (ready=0) sibling, matching the
// scheduler's structural-completeness guard (unready rows at discovery time
// force full recovery in Publish, which replaces and activates every kind
// before this runs). When dueOnly is true, it also enforces retry_at <= now so
// delayed backoff tickets stay untouched during automatic boot catch-up.
func loadReadyDerivedWork(ctx context.Context, store *sqlite.Store, dueOnly bool, now time.Time) ([]anchors.DerivedWork, error) {
	query := `
		SELECT w.kind, w.path, w.generation, w.attempt, w.retry_at, w.ready,
		       COALESCE(g.generation, 0), COALESCE(g.revision, 0)
		FROM derived_work w
		LEFT JOIN derived_work_epoch g ON g.kind = w.kind
		WHERE w.ready = 1
		  AND NOT EXISTS(SELECT 1 FROM derived_work pending WHERE pending.kind = w.kind AND pending.ready = 0)
	`
	var args []any
	if dueOnly {
		query += ` AND w.retry_at <= ?`
		args = append(args, now.UnixMilli())
	}
	query += ` ORDER BY w.kind, w.path`
	rows, err := store.DB().QueryContext(ctx, query, args...)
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

func mergeReadyDerivedWork(ctx context.Context, store *sqlite.Store, activated []anchors.DerivedWork, dueOnly bool, now time.Time) ([]anchors.DerivedWork, error) {
	ready, err := loadReadyDerivedWork(ctx, store, dueOnly, now)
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
