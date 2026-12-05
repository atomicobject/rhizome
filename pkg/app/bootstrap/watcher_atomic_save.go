package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// atomicSaveParentDir returns the slash-normalized vault-relative parent
// directory ("" for vault root) when rel is a hidden-basename file inside a
// non-hidden (or explicitly included hidden) directory.
func atomicSaveParentDir(rel string, hiddenIncluded func(string, bool) bool) (string, bool) {
	trimmed := strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if trimmed == "" {
		return "", false
	}
	if !strings.HasPrefix(path.Base(trimmed), ".") {
		return "", false
	}
	parent := path.Dir(trimmed)
	if parent == "." {
		return "", true
	}
	if !watchhub.HasHiddenSegment(parent) {
		return parent, true
	}
	if hiddenIncluded != nil && hiddenIncluded(parent, true) {
		return parent, true
	}
	return "", false
}

type atomicChildCandidate struct {
	rel     string
	codeRel string
	abs     string
	info    os.FileInfo
}

type atomicCodeFileRow struct {
	hash  string
	mtime int64
}

// scanAtomicParentDirs non-recursively inspects each parent directory recorded
// from a hidden-file rename (macOS kqueue atomic save) and adds only visible
// files that actually appeared or changed relative to SQLite into dirty.
func (w *unifiedSemanticWatcher) scanAtomicParentDirs(ctx context.Context, dirs map[string]struct{}, dirty map[string]watchDirtyKind) error {
	if len(dirs) == 0 || strings.TrimSpace(w.vaultPath) == "" || w.intelStore == nil {
		return nil
	}
	matcher := obsidian.LoadVaultIgnoreMatcher(w.vaultPath, w.vaultDef.Excludes)
	var candidates []atomicChildCandidate
	for dir := range dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		absDir := w.vaultPath
		if dir != "" {
			absDir = filepath.Join(w.vaultPath, filepath.FromSlash(dir))
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			rel := name
			if dir != "" {
				rel = dir + "/" + name
			}
			if _, exists := dirty[rel]; exists {
				continue
			}
			if w.shouldDropVaultRelPath(rel) || classifyInternalChange(rel).any() {
				continue
			}
			if matcher != nil && matcher.IsIgnored(rel, false) {
				continue
			}
			abs := filepath.Join(w.vaultPath, filepath.FromSlash(rel))
			info, err := os.Stat(abs)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			candidates = append(candidates, atomicChildCandidate{
				rel:     rel,
				codeRel: string(paths.NormalizeCode(rel)),
				abs:     abs,
				info:    info,
			})
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	notePaths := make([]string, 0, len(candidates))
	codePaths := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if np, err := paths.CleanNotePath(c.rel); err == nil && np.String() == c.rel {
			notePaths = append(notePaths, c.rel)
		}
		if c.codeRel != "" {
			codePaths = append(codePaths, c.codeRel)
		}
	}
	noteRows, err := w.intelStore.DurableNoteMetadataRowsByPaths(ctx, notePaths)
	if err != nil {
		return err
	}
	fileRows, err := loadAtomicCodeFileRows(ctx, w.intelStore, codePaths)
	if err != nil {
		return err
	}
	var codeRefRows map[string]semdb.CodeRefFileRow
	if w.codeCfg.Enabled {
		codeRefRows, err = loadAtomicCodeRefFileRows(ctx, w.intelStore, codePaths)
		if err != nil {
			return err
		}
	}

	var (
		selectorLoaded bool
		selector       noteownership.Selector
		codeRefCfg     *coderefs.Config
	)
	if w.codeCfg.Enabled {
		codeRefCfg = coderefs.NewConfig(true, w.codeCfg.CodeRefIncludes, w.codeCfg.CodeRefExcludes)
	}
	ensureSelector := func() (noteownership.Selector, bool) {
		if selectorLoaded {
			return selector, true
		}
		selectorLoaded = true
		roots := liveCodeRoots(w.vaultPath, w.codeCfg)
		compiled, compileErr := noteownership.CompileSelector(noteownership.SelectorInput{
			VaultDefinition: w.vaultDef,
			Registry:        w.noteRuntime.Registry(),
			CodeRoots:       roots,
			CodeLanguage: func(ref paths.CodePathRef) codeanchor.Lang {
				lang, _ := codeanchor.LangForPath(ref.Abs.String())
				if w.codeCfg.AutomaticScope && w.codeCfg.LanguageDisabled(lang) {
					return ""
				}
				return lang
			},
		})
		if compileErr != nil {
			return noteownership.Selector{}, false
		}
		selector = compiled
		return selector, true
	}

	now := w.opts.Now()
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if row, ok := noteRows[c.rel]; ok {
			if c.info.Size() != row.Size || c.info.ModTime().Unix() != row.Mtime {
				dirty[c.rel] = watchDirtyModified
				continue
			}
			if shouldVerifySameStatHash(len(candidates), now, c.info.ModTime()) {
				if changed, err := fileHashDiffers(c.abs, row.ContentHash); err == nil && changed {
					dirty[c.rel] = watchDirtyModified
				}
			}
			continue
		}
		if row, ok := fileRows[c.codeRel]; ok {
			if len(candidates) <= 64 || c.info.ModTime().Unix() >= row.mtime-2 || absTimeDiff(now, c.info.ModTime()) <= 5*time.Second {
				if changed, err := fileHashDiffers(c.abs, row.hash); err == nil && changed {
					dirty[c.rel] = watchDirtyModified
				}
			}
			continue
		}
		if row, ok := codeRefRows[c.codeRel]; ok {
			if c.info.Size() != row.Size || c.info.ModTime().UnixNano() != row.Mtime {
				dirty[c.rel] = watchDirtyModified
				continue
			}
			if shouldVerifySameStatHash(len(candidates), now, c.info.ModTime()) {
				if changed, err := fileHashDiffers(c.abs, row.ContentHash); err == nil && changed {
					dirty[c.rel] = watchDirtyModified
				}
			}
			continue
		}
		if sel, ok := ensureSelector(); ok {
			if selection, selErr := sel.Select(paths.RelPath(c.rel)); selErr == nil {
				if (selection.Owner == notediscovery.Note && w.noteRuntime.CanProject(selection.Provider)) || selection.Owner == notediscovery.Code {
					dirty[c.rel] = watchDirtyCreated
					continue
				}
			}
		}
		if codeRefCfg != nil && coderefs.MatchesConfig(c.rel, codeRefCfg, matcher) {
			dirty[c.rel] = watchDirtyCreated
		}
	}
	return nil
}

func shouldVerifySameStatHash(candidateCount int, now, modTime time.Time) bool {
	return candidateCount <= 64 || absTimeDiff(now, modTime) <= 5*time.Second
}

func absTimeDiff(a, b time.Time) time.Duration {
	d := a.Sub(b)
	if d < 0 {
		return -d
	}
	return d
}

func fileHashDiffers(abs, wantHash string) (bool, error) {
	data, err := os.ReadFile(abs)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) != wantHash, nil
}

func loadAtomicCodeFileRows(ctx context.Context, store *semdb.Store, codePaths []string) (map[string]atomicCodeFileRow, error) {
	out := make(map[string]atomicCodeFileRow)
	if store == nil || store.DB() == nil || len(codePaths) == 0 {
		return out, nil
	}
	for batch := range slices.Chunk(codePaths, 400) {
		args := make([]any, len(batch))
		for i, p := range batch {
			args[i] = p
		}
		holders := "?" + strings.Repeat(",?", len(batch)-1)
		rows, err := store.DB().QueryContext(ctx, `SELECT path, COALESCE(hash, ''), COALESCE(mtime, 0) FROM files WHERE path IN (`+holders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p string
			var r atomicCodeFileRow
			if err := rows.Scan(&p, &r.hash, &r.mtime); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[p] = r
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

func loadAtomicCodeRefFileRows(ctx context.Context, store *semdb.Store, codePaths []string) (map[string]semdb.CodeRefFileRow, error) {
	out := make(map[string]semdb.CodeRefFileRow)
	if store == nil || store.DB() == nil || len(codePaths) == 0 {
		return out, nil
	}
	for batch := range slices.Chunk(codePaths, 400) {
		args := make([]any, len(batch))
		for i, p := range batch {
			args[i] = p
		}
		holders := "?" + strings.Repeat(",?", len(batch)-1)
		rows, err := store.DB().QueryContext(ctx, `SELECT path, mtime, size, content_hash, indexer_version, updated_at FROM code_ref_files WHERE path IN (`+holders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r semdb.CodeRefFileRow
			if err := rows.Scan(&r.Path, &r.Mtime, &r.Size, &r.ContentHash, &r.IndexerVersion, &r.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[r.Path] = r
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}
