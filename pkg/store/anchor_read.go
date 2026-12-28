package store

import (
	"context"
	"database/sql"
	"encoding/json"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
)

func scanAnchor(rows *sql.Rows, leading ...any) (codeanchor.Anchor, error) {
	var a codeanchor.Anchor
	var kind, lang, baseLang, basePkg, baseName, annLang, annPkg, annName, annArgs string
	var baseMember int
	var pathPrefix sql.NullString
	if err := rows.Scan(append(leading, &a.ID, &a.Label, &kind, &lang, &baseLang, &basePkg, &baseName, &baseMember, &annLang, &annPkg, &annName, &annArgs, &pathPrefix)...); err != nil {
		return a, err
	}
	a.Kind = codeanchor.AnchorKind(kind)
	a.Lang = codeanchor.Lang(lang)
	if pathPrefix.Valid {
		a.PathPrefix = pathPrefix.String
	}
	if baseName != "" {
		a.BaseSym = &codeanchor.SymbolRef{Lang: codeanchor.Lang(baseLang), Pkg: basePkg, Name: baseName, Member: baseMember != 0}
	}
	if annName != "" {
		selector := codeanchor.AnnotationSelector{
			Symbol: codeanchor.SymbolRef{Lang: codeanchor.Lang(annLang), Pkg: annPkg, Name: annName},
		}
		if annArgs != "" {
			_ = json.Unmarshal([]byte(annArgs), &selector.ArgFilters)
		}
		a.Ann = &selector
	}
	return a, nil
}

func existingAnchorsByLabels(ctx context.Context, tx *sql.Tx, labels []string) (map[string]codeanchor.Anchor, error) {
	existing := make(map[string]codeanchor.Anchor)
	if len(labels) == 0 {
		return existing, nil
	}
	err := queryPathBatches(ctx, tx, labels, `
		SELECT id, label, kind, lang, base_lang, base_pkg, base_name, base_member, ann_lang, ann_pkg, ann_name, ann_args_json, path_prefix
		FROM anchors WHERE label IN (%s)
	`, func(rows *sql.Rows) error {
		a, err := scanAnchor(rows)
		if err != nil {
			return err
		}
		existing[a.Label] = a
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Fetch globs for existing glob anchors.
	var globIDs []int64
	for _, a := range existing {
		if a.Kind == codeanchor.AnchorGlob {
			globIDs = append(globIDs, a.ID)
		}
	}
	if len(globIDs) == 0 {
		return existing, nil
	}
	globsByID := make(map[int64][]string)
	err = queryInBatches(ctx, tx, globIDs, sqliteValuesBatchMaxParams, func(holders string, batch []any) (string, []any) {
		return `SELECT anchor_id, pattern FROM anchor_globs WHERE anchor_id IN (` + holders + `)`, batch
	}, func(rows *sql.Rows) error {
		var anchorID int64
		var pattern string
		if err := rows.Scan(&anchorID, &pattern); err != nil {
			return err
		}
		globsByID[anchorID] = append(globsByID[anchorID], pattern)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Attach globs to existing anchors.
	for label, a := range existing {
		if globs, ok := globsByID[a.ID]; ok {
			a.Globs = globs
			existing[label] = a
		}
	}

	return existing, nil
}

func (s *Store) readAnchors(ctx context.Context, rows *sql.Rows) ([]codeanchor.Anchor, error) {
	defer rows.Close()

	var res []codeanchor.Anchor
	var globIDs []int64
	for rows.Next() {
		a, err := scanAnchor(rows)
		if err != nil {
			return nil, err
		}
		if a.Kind == codeanchor.AnchorGlob {
			globIDs = append(globIDs, a.ID)
		}
		res = append(res, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(globIDs) > 0 {
		byID, err := s.globsByAnchorIDs(ctx, globIDs)
		if err != nil {
			return nil, err
		}
		for i := range res {
			if res[i].Kind == codeanchor.AnchorGlob {
				res[i].Globs = byID[res[i].ID]
			}
		}
	}
	return res, nil
}
