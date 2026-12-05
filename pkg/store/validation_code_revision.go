package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
)

// ValidationCodeIndexRevision computes a deterministic, timestamp-free digest
// of the persisted code-index facts that validation reads. It excludes wall-clock
// mtimes, updated_at timestamps, and autoincrement row IDs so equivalent rebuilt
// indexes in different vault directories produce the same revision.
func (s *Store) ValidationCodeIndexRevision(ctx context.Context) (string, error) {
	if s == nil || s.db == nil {
		return "", nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		indexerVersion    sql.NullString
		scopeConfigHash   sql.NullString
		indexedAtPresent  int
		codeAnchorCount   int
		symbolRefCount    int
		symbolCount       int
		symbolMinFQN      string
		symbolMaxFQN      string
		symbolFQNLenTotal int64
	)
	if err := tx.QueryRowContext(ctx, `
		SELECT
			(SELECT value FROM index_metadata WHERE key = ?),
			(SELECT value FROM index_metadata WHERE key = ?),
			CASE WHEN EXISTS (SELECT 1 FROM files WHERE mtime > 0) THEN 1 ELSE 0 END,
			(SELECT COUNT(*) FROM intel_code_anchors),
			(SELECT COUNT(*) FROM intel_symbol_refs),
			(SELECT COUNT(*) FROM symbols),
			COALESCE((SELECT MIN(fqn) FROM symbols), ''),
			COALESCE((SELECT MAX(fqn) FROM symbols), ''),
			COALESCE((SELECT SUM(length(fqn)) FROM symbols), 0)
	`, MetaKeyIndexerVersion, MetaKeyScopeConfigHash).Scan(
		&indexerVersion,
		&scopeConfigHash,
		&indexedAtPresent,
		&codeAnchorCount,
		&symbolRefCount,
		&symbolCount,
		&symbolMinFQN,
		&symbolMaxFQN,
		&symbolFQNLenTotal,
	); err != nil {
		return "", err
	}

	digest := sha256.New()
	_, _ = digest.Write([]byte("validation-code-index-revision:v1\n"))
	header, err := json.Marshal([]any{
		indexerVersion.Valid, indexerVersion.String,
		scopeConfigHash.Valid, scopeConfigHash.String,
		indexedAtPresent != 0,
		codeAnchorCount, symbolRefCount,
		symbolCount, symbolMinFQN, symbolMaxFQN, symbolFQNLenTotal,
	})
	if err != nil {
		return "", err
	}
	_, _ = digest.Write(header)
	_, _ = digest.Write([]byte{'\n'})

	fileRows, err := tx.QueryContext(ctx, `
		SELECT path, lang, COALESCE(hash, ''), COALESCE(indexer_version, ''), parse_status
		FROM files
		ORDER BY path
	`)
	if err != nil {
		return "", err
	}
	var path, lang, hash, version, parseStatus string
	for fileRows.Next() {
		if err := fileRows.Scan(&path, &lang, &hash, &version, &parseStatus); err != nil {
			_ = fileRows.Close()
			return "", err
		}
		fmt.Fprintf(digest, "f:%d:%s:%d:%s:%d:%s:%d:%s:%d:%s\n",
			len(path), path, len(lang), lang, len(hash), hash, len(version), version, len(parseStatus), parseStatus)
	}
	if err := fileRows.Err(); err != nil {
		_ = fileRows.Close()
		return "", err
	}
	if err := fileRows.Close(); err != nil {
		return "", err
	}

	anchorRows, err := tx.QueryContext(ctx, `
		SELECT
			COALESCE(n.path, ''), a.label, a.kind, COALESCE(a.lang, ''),
			COALESCE(a.base_lang, ''), COALESCE(a.base_pkg, ''), COALESCE(a.base_name, ''), a.base_member,
			COALESCE(a.ann_lang, ''), COALESCE(a.ann_pkg, ''), COALESCE(a.ann_name, ''), COALESCE(a.ann_args_json, ''),
			COALESCE(a.path_prefix, ''), COALESCE(ag.pattern, '')
		FROM anchors a
		LEFT JOIN note_anchors na ON na.anchor_id = a.id
		LEFT JOIN notes n ON n.id = na.note_id
		LEFT JOIN anchor_globs ag ON ag.anchor_id = a.id
		ORDER BY
			COALESCE(n.path, ''), a.label, a.kind, COALESCE(a.lang, ''),
			COALESCE(a.base_lang, ''), COALESCE(a.base_pkg, ''), COALESCE(a.base_name, ''), a.base_member,
			COALESCE(a.ann_lang, ''), COALESCE(a.ann_pkg, ''), COALESCE(a.ann_name, ''), COALESCE(a.ann_args_json, ''),
			COALESCE(a.path_prefix, ''), COALESCE(ag.pattern, '')
	`)
	if err != nil {
		return "", err
	}
	var owner, label, kind, aLang, baseLang, basePkg, baseName, annLang, annPkg, annName, annArgs, pathPrefix, glob string
	var baseMember int
	for anchorRows.Next() {
		if err := anchorRows.Scan(
			&owner, &label, &kind, &aLang,
			&baseLang, &basePkg, &baseName, &baseMember,
			&annLang, &annPkg, &annName, &annArgs, &pathPrefix, &glob,
		); err != nil {
			_ = anchorRows.Close()
			return "", err
		}
		encoded, err := json.Marshal([]any{
			owner, label, kind, aLang,
			baseLang, basePkg, baseName, baseMember,
			annLang, annPkg, annName, annArgs, pathPrefix, glob,
		})
		if err != nil {
			_ = anchorRows.Close()
			return "", err
		}
		_, _ = digest.Write([]byte("a:"))
		_, _ = digest.Write(encoded)
		_, _ = digest.Write([]byte{'\n'})
	}
	if err := anchorRows.Err(); err != nil {
		_ = anchorRows.Close()
		return "", err
	}
	if err := anchorRows.Close(); err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", digest.Sum(nil)), nil
}
