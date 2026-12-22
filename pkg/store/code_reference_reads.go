package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
)

const bareReferrerModuleBatchSize = 400

// symbolRefMatchSQL finds the targets of the requested refs. A first index runs
// before ANALYZE, and without statistics SQLite prefers the covering unique index
// and scans every target of the language per ref, so the seek indexes are named.
var symbolRefMatchSQL = []string{
	`
		INSERT OR IGNORE INTO temp_symbol_ref_matches(key, target_id)
		SELECT t.key, dst.target_id
		FROM temp_symbol_refs t
		JOIN intel_symbol_ref_targets dst INDEXED BY idx_intel_symbol_ref_targets_name
		  ON t.pkg = ''
		 AND dst.dst_lang = t.lang
		 AND dst.dst_name = t.name
		 AND dst.dst_member = t.member
	`,
	`
		INSERT OR IGNORE INTO temp_symbol_ref_matches(key, target_id)
		SELECT t.key, dst.target_id
		FROM temp_symbol_refs t
		JOIN intel_symbol_ref_targets dst INDEXED BY idx_intel_symbol_ref_targets_fqn
		  ON t.pkg != ''
		 AND dst.dst_lang = t.lang
		 AND dst.dst_fqn = t.fqn
		 AND dst.dst_member = t.member
	`,
}

func scopedBareSymbolRefSQL(moduleHolders string) string {
	if moduleHolders == "" {
		return `
			WITH matched_files AS (
				SELECT DISTINCT r.src_file_id
				FROM intel_symbol_ref_targets dst
				CROSS JOIN intel_symbol_refs r
				  ON r.dst_target_id = dst.target_id
				WHERE dst.dst_lang = ?
				  AND dst.dst_pkg = ''
				  AND dst.dst_name = ?
				  AND dst.dst_member = ?
			)
			SELECT sf.path
			FROM matched_files mf
			CROSS JOIN intel_symbol_ref_files sf ON sf.file_id = mf.src_file_id
			ORDER BY sf.path
		`
	}
	return fmt.Sprintf(`
		WITH matched_files AS (
			SELECT DISTINCT r.src_file_id
			FROM intel_symbol_ref_targets dst
			CROSS JOIN intel_symbol_refs r
			  ON r.dst_target_id = dst.target_id
			WHERE dst.dst_lang = ?
			  AND dst.dst_pkg = ''
			  AND dst.dst_name = ?
			  AND dst.dst_member = ?
		)
		SELECT sf.path
		FROM matched_files mf
		CROSS JOIN intel_symbol_ref_files sf ON sf.file_id = mf.src_file_id
		WHERE EXISTS (
			SELECT 1
			FROM intel_module_defs d
			WHERE d.src_path = sf.path
			  AND d.lang = ?
			  AND d.module IN (%s)
		)
		OR NOT EXISTS (
			SELECT 1
			FROM intel_module_defs d
			WHERE d.src_path = sf.path
			  AND d.lang = ?
			  AND d.module != ''
		)
		ORDER BY sf.path
	`, moduleHolders)
}

// SymbolRefsByPaths returns stored symbol-ref rows keyed by source path.
func (s *Store) SymbolRefsByPaths(ctx context.Context, paths []string) (map[string][]codeanchor.SymbolRefRow, error) {
	normalized := normalizeNonEmptyStrings(normalizeCodePathInputs(paths))
	if len(normalized) == 0 {
		return map[string][]codeanchor.SymbolRefRow{}, nil
	}
	out := make(map[string][]codeanchor.SymbolRefRow, len(normalized))
	err := queryPathBatches(ctx, s.db, normalized, `
		SELECT sf.path, r.owner_fqn, r.ref_kind, t.dst_lang, t.dst_pkg, t.dst_name, t.dst_fqn, t.dst_member
		FROM intel_symbol_refs r
		JOIN intel_symbol_ref_files sf ON sf.file_id = r.src_file_id
		JOIN intel_symbol_ref_targets t ON t.target_id = r.dst_target_id
		WHERE sf.path IN (%s)
		ORDER BY sf.path, r.owner_fqn, r.ref_kind, t.dst_lang, t.dst_pkg, t.dst_name
	`, func(rows *sql.Rows) error {
		var row codeanchor.SymbolRefRow
		var refKind string
		var dstLang string
		var dstMember int
		if err := rows.Scan(&row.SrcPath, &row.OwnerFQN, &refKind, &dstLang, &row.DstPkg, &row.DstName, &row.DstFQN, &dstMember); err != nil {
			return err
		}
		row.RefKind = codeanchor.RefKind(refKind)
		row.DstLang = codeanchor.Lang(dstLang)
		row.DstMember = dstMember != 0
		out[row.SrcPath] = append(out[row.SrcPath], row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ImportRefsByPaths returns stored import-ref rows keyed by source path.
func (s *Store) ImportRefsByPaths(ctx context.Context, paths []string) (map[string][]codeanchor.ImportRefRow, error) {
	normalized := normalizeNonEmptyStrings(normalizeCodePathInputs(paths))
	if len(normalized) == 0 {
		return map[string][]codeanchor.ImportRefRow{}, nil
	}
	out := make(map[string][]codeanchor.ImportRefRow, len(normalized))
	err := queryPathBatches(ctx, s.db, normalized, `
		SELECT src_path, module
		FROM intel_import_refs
		WHERE src_path IN (%s)
		ORDER BY src_path, module
	`, func(rows *sql.Rows) error {
		var row codeanchor.ImportRefRow
		if err := rows.Scan(&row.SrcPath, &row.Module); err != nil {
			return err
		}
		out[row.SrcPath] = append(out[row.SrcPath], row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ModuleDefsByPaths returns stored module-def rows keyed by source path.
func (s *Store) ModuleDefsByPaths(ctx context.Context, paths []string) (map[string][]codeanchor.ModuleDefRow, error) {
	normalized := normalizeNonEmptyStrings(normalizeCodePathInputs(paths))
	if len(normalized) == 0 {
		return map[string][]codeanchor.ModuleDefRow{}, nil
	}
	out := make(map[string][]codeanchor.ModuleDefRow, len(normalized))
	err := queryPathBatches(ctx, s.db, normalized, `
		SELECT src_path, lang, module
		FROM intel_module_defs
		WHERE src_path IN (%s)
		ORDER BY src_path, lang, module
	`, func(rows *sql.Rows) error {
		var row codeanchor.ModuleDefRow
		var lang string
		if err := rows.Scan(&row.SrcPath, &lang, &row.Module); err != nil {
			return err
		}
		row.Lang = codeanchor.Lang(lang)
		out[row.SrcPath] = append(out[row.SrcPath], row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReferrerPathsByBareSymbolRefsInModules returns caller paths keyed by query.Key
// that hold bare symbol references (dst_pkg == "") matching each query. When
// ScopeModules is non-empty, callers with module metadata for Lang are filtered
// to ScopeModules while callers lacking module metadata for Lang are retained as
// a conservative fallback.
func (s *Store) ReferrerPathsByBareSymbolRefsInModules(
	ctx context.Context,
	queries []codeanchor.ScopedBareSymbolRefQuery,
) (map[string][]string, error) {
	if len(queries) == 0 {
		return map[string][]string{}, nil
	}
	result := make(map[string][]string, len(queries))
	for _, q := range queries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key := strings.TrimSpace(q.Key)
		lang := strings.TrimSpace(string(q.Lang))
		name := strings.TrimSpace(q.Name)
		if key == "" || lang == "" || name == "" {
			continue
		}
		member := 0
		if q.Lang == codeanchor.LangPhp && q.Member {
			member = 1
		}
		mods := normalizeNonEmptyStrings(q.ScopeModules)
		if len(mods) == 0 {
			rows, err := s.db.QueryContext(ctx, scopedBareSymbolRefSQL(""), lang, name, member)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					_ = rows.Close()
					return nil, err
				}
				result[key] = append(result[key], p)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = rows.Close()
			continue
		}

		for modBatch := range slices.Chunk(mods, bareReferrerModuleBatchSize) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			holders, modArgs := placeholders(modBatch)
			args := make([]any, 0, 5+len(modArgs))
			args = append(args, lang, name, member, lang)
			args = append(args, modArgs...)
			args = append(args, lang)
			rows, err := s.db.QueryContext(ctx, scopedBareSymbolRefSQL(holders), args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					_ = rows.Close()
					return nil, err
				}
				result[key] = append(result[key], p)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = rows.Close()
		}
	}
	for key, paths := range result {
		if len(paths) > 1 {
			result[key] = normalizeNonEmptyStrings(paths)
		}
	}
	return result, nil
}
