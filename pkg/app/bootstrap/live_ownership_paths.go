package bootstrap

// Path and snapshot helpers shared by the ownership reconciliation batch.

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// liveIndexPaths collects all resolved SQLite index database paths configured
// for the runtime so vault-local databases and their sidecars are dropped at
// watchhub ingress and watcher reconciliation.
func liveIndexPaths(cfg repoconfig.Resolved) []string {
	codeEmbCfg, _ := cfg.CodeEmbeddingsFor(cfg.NoteEmbeddings)
	raw := []string{
		cfg.Code.IndexPath,
		cfg.NoteEmbeddings.IndexPath,
		cfg.CodeEmbeddings.IndexPath,
		codeEmbCfg.IndexPath,
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func buildWatcherIndexExclusions(vaultPath string, cfg *repoconfig.Resolved) map[string]struct{} {
	if cfg == nil || strings.TrimSpace(vaultPath) == "" {
		return nil
	}
	vp, err := paths.NewVaultPaths(vaultPath)
	if err != nil {
		return nil
	}
	return watchhub.BuildIndexPathExclusions(vp, liveIndexPaths(*cfg))
}

func (w *unifiedSemanticWatcher) shouldDropVaultRelPath(rel string) bool {
	if watchhub.ShouldDropVaultRelPath(rel) {
		return true
	}
	if w == nil {
		return false
	}
	if w.watchHub != nil && w.watchHub.ShouldDropVaultRelPath(rel) {
		return true
	}
	if excluded := w.indexPathExclusions.Load(); excluded != nil {
		return watchhub.MatchesExcludedRelPath(*excluded, rel)
	}
	return false
}

// isValidationOnlyEligiblePath reports whether a non-indexed vault-relative
// file path may affect validation checks and should trigger ValidationInvalidated.
func (w *unifiedSemanticWatcher) isValidationOnlyEligiblePath(rel string) bool {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" {
		return false
	}
	if w.shouldDropVaultRelPath(rel) {
		return false
	}
	if !watchhub.HasHiddenSegment(rel) {
		return true
	}
	return watchhub.IsValidationAllowedHiddenPath(rel)
}

// hiddenPathExplicitlyIncluded reports whether a hidden-segment path falls
// under a hidden directory explicitly named in notes.includes (such as
// `.kb/curation/_conflicts.md`). Dotfiles (basenames starting with `.`) are
// never index-eligible notes.
func (w *unifiedSemanticWatcher) hiddenPathExplicitlyIncluded(rel string, isDir bool) bool {
	if w == nil {
		return false
	}
	includesPtr := w.noteIncludes.Load()
	if includesPtr == nil || len(*includesPtr) == 0 {
		return false
	}
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" {
		return false
	}
	parts := strings.Split(rel, "/")
	if !isDir && strings.HasPrefix(parts[len(parts)-1], ".") {
		return false
	}
	hiddenDir := ""
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			hiddenDir = strings.Join(parts[:i+1], "/")
		}
	}
	if hiddenDir == "" {
		return false
	}
	prefix := strings.ToLower(hiddenDir) + "/"
	for _, raw := range *includesPtr {
		pat := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "./")
		if strings.HasPrefix(strings.ToLower(pat), prefix) {
			return true
		}
	}
	return false
}

func (w *unifiedSemanticWatcher) setWatcherPathPolicy(vaultDef obsidian.VaultDefinition, cfg *repoconfig.Resolved) {
	if w == nil {
		return
	}
	excluded := buildWatcherIndexExclusions(w.vaultPath, cfg)
	w.indexPathExclusions.Store(&excluded)
	includes := append([]string(nil), vaultDef.Includes...)
	w.noteIncludes.Store(&includes)
}

// scopedOwnedPaths returns the canonical paths from a scoped discovery that
// have either a current or a previous note/code index owner, plus non-anchor
// code_ref_files paths when code indexing is enabled. Paths with none of these
// owners are validation-only and must not enter indexcore.Publish.
func (w *unifiedSemanticWatcher) scopedOwnedPaths(ctx context.Context, requested []paths.RelPath, d indexcore.Discovery) ([]paths.RelPath, error) {
	ownedSet := make(map[paths.RelPath]struct{}, len(requested))
	for _, c := range d.Snapshot.Candidates() {
		if c.Owner == notediscovery.Note || c.Owner == notediscovery.Code ||
			c.PreviousOwner == notediscovery.Note || c.PreviousOwner == notediscovery.Code {
			ownedSet[c.Path] = struct{}{}
		}
	}
	if w != nil && w.codeCfg.CodeRefsEnabled() && len(ownedSet) < len(requested) {
		codeRefCfg := coderefs.NewConfig(true, w.codeCfg.CodeRefIncludes, w.codeCfg.CodeRefExcludes)
		matcher := obsidian.LoadVaultIgnoreMatcher(w.vaultPath, w.vaultDef.Excludes)
		var unmatched []paths.RelPath
		for _, rel := range requested {
			if _, already := ownedSet[rel]; already {
				continue
			}
			if coderefs.MatchesConfig(rel.String(), codeRefCfg, matcher) {
				ownedSet[rel] = struct{}{}
				continue
			}
			unmatched = append(unmatched, rel)
		}
		if len(unmatched) > 0 && w.intelStore != nil {
			lookup := make([]string, 0, len(unmatched))
			for _, rel := range unmatched {
				lookup = append(lookup, string(paths.NormalizeCode(rel.String())))
			}
			tracked, err := w.intelStore.CodeRefFilesByPaths(ctx, lookup)
			if err != nil {
				return nil, err
			}
			for _, rel := range unmatched {
				if _, ok := tracked[string(paths.NormalizeCode(rel.String()))]; ok {
					ownedSet[rel] = struct{}{}
				}
			}
		}
	}
	if len(ownedSet) == 0 {
		return nil, nil
	}
	owned := make([]paths.RelPath, 0, len(ownedSet))
	for p := range ownedSet {
		owned = append(owned, p)
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i] < owned[j] })
	return owned, nil
}

// collectValidationOnlyPaths implements the coarse live validation rule: any
// validation-eligible vault file event in validationOnly or processed that did
// not produce an index delta emits one coalesced ValidationInvalidated for the
// batch. Hidden tool files outside admitted validation roots are excluded.
func (w *unifiedSemanticWatcher) collectValidationOnlyPaths(
	processed map[string]watchDirtyKind,
	validationOnly map[string]struct{},
	seenInternal map[string]struct{},
	result indexcore.Result,
) []string {
	if len(processed) == 0 && len(validationOnly) == 0 {
		return nil
	}
	indexed := make(map[string]struct{}, len(result.Notes.ChangedPaths)+len(result.Notes.DeletedPaths)+len(result.Code.IndexedPaths)+len(result.CodeRetirements))
	for _, p := range result.Notes.ChangedPaths {
		indexed[p] = struct{}{}
	}
	for _, p := range result.Notes.DeletedPaths {
		indexed[p] = struct{}{}
	}
	for _, p := range result.Code.IndexedPaths {
		indexed[p] = struct{}{}
	}
	for _, p := range result.CodeRetirements {
		indexed[p] = struct{}{}
	}
	seen := make(map[string]struct{}, len(processed)+len(validationOnly))
	var out []string
	consider := func(rel string) {
		if _, dup := seen[rel]; dup {
			return
		}
		if _, isInternal := seenInternal[rel]; isInternal {
			return
		}
		if _, isIndexed := indexed[rel]; isIndexed {
			return
		}
		if !w.isValidationOnlyEligiblePath(rel) {
			return
		}
		seen[rel] = struct{}{}
		out = append(out, rel)
	}
	for rel := range validationOnly {
		consider(rel)
	}
	for rel := range processed {
		consider(rel)
	}
	sort.Strings(out)
	return out
}
