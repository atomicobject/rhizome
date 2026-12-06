package store

import (
	"context"
	"database/sql"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
)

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
