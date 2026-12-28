package watchhub

import (
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

var indexDatabaseSidecarSuffixes = []string{
	"",
	"-wal",
	"-shm",
	"-journal",
	".init.lock",
}

// BuildIndexPathExclusions resolves vault-local SQLite index database paths
// into a case-normalized vault-relative exclusion set covering each database
// file and its SQLite/schema-init sidecars (-wal, -shm, -journal, .init.lock).
// Paths outside the vault are ignored.
func BuildIndexPathExclusions(vault paths.VaultPaths, indexPaths []string) map[string]struct{} {
	if len(indexPaths) == 0 || vault.Root() == "" {
		return nil
	}
	var excluded map[string]struct{}
	for _, raw := range indexPaths {
		rel, ok := resolveVaultRelIndexPath(vault, raw)
		if !ok {
			continue
		}
		if excluded == nil {
			excluded = make(map[string]struct{}, len(indexPaths)*len(indexDatabaseSidecarSuffixes))
		}
		for _, suffix := range indexDatabaseSidecarSuffixes {
			excluded[paths.CaseKey(rel+suffix)] = struct{}{}
		}
	}
	return excluded
}

// MatchesExcludedRelPath reports whether rel matches a path in excluded (built
// by BuildIndexPathExclusions).
func MatchesExcludedRelPath(excluded map[string]struct{}, rel string) bool {
	if len(excluded) == 0 || strings.TrimSpace(rel) == "" {
		return false
	}
	norm := paths.NormalizeRelPathAuto(rel)
	if norm == "" {
		return false
	}
	_, ok := excluded[paths.CaseKey(norm)]
	return ok
}

func resolveVaultRelIndexPath(vault paths.VaultPaths, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	candidate := raw
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(vault.Root(), filepath.FromSlash(candidate))
	}
	candidate = resolveExistingAncestors(filepath.Clean(candidate))
	rel, err := vault.RelStrict(candidate)
	if err != nil || rel.String() == "" {
		return "", false
	}
	norm := paths.NormalizeRelPathAuto(rel.String())
	if norm == "" {
		return "", false
	}
	return norm, true
}

func resolveExistingAncestors(abs string) string {
	var tail []string
	cur := abs
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// HasHiddenSegment reports whether any slash-delimited segment of rel starts
// with '.'.
func HasHiddenSegment(rel string) bool {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// HiddenPathExplicitlyIncluded reports whether a pattern names the deepest
// hidden directory in rel. A hidden file itself never matches.
func HiddenPathExplicitlyIncluded(includes []string, rel string, isDir bool) bool {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" || len(includes) == 0 {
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
	for _, raw := range includes {
		pat := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "./")
		if strings.HasPrefix(strings.ToLower(pat), prefix) {
			return true
		}
	}
	return false
}

// IsValidationAllowedHiddenPath reports whether a hidden-segment vault-relative
// path belongs to one of the hidden locations validation inspects on disk:
// admitted .rhizome/ assets, .obsidianignore, or .agents/skills/ (without nested
// dot-segments).
func IsValidationAllowedHiddenPath(rel string) bool {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" {
		return false
	}
	if ShouldDropVaultRelPath(rel) {
		return false
	}
	lower := strings.ToLower(rel)
	if lower == ".obsidianignore" {
		return true
	}
	if strings.HasPrefix(lower, ".rhizome/") {
		return true
	}
	if rest, ok := strings.CutPrefix(rel, ".agents/skills/"); ok && rest != "" && !HasHiddenSegment(rest) {
		return true
	}
	return false
}

// isValidationRelevantIgnoredPath reports whether an ignored vault-relative
// file path may affect validation checks. Non-hidden files (e.g., ignored notes
// resolved by Obsidian link checks) and explicitly allowed hidden validation
// assets are retained; hidden tool caches/dotfiles (.golangci-cache, .obsidian,
// .gomodcache, .foo.swp) are dropped.
func isValidationRelevantIgnoredPath(rel string) bool {
	if !HasHiddenSegment(rel) {
		return true
	}
	return IsValidationAllowedHiddenPath(rel)
}

// IsRecipeFile reports whether path has a query-recipe file extension matching
// pkg/ontology/queryrecipe's loader (.md, .markdown, .yaml, .yml).
func IsRecipeFile(path string) bool {
	switch strings.ToLower(filepath.Ext(filepath.ToSlash(strings.TrimSpace(path)))) {
	case ".md", ".markdown", ".yaml", ".yml":
		return true
	default:
		return false
	}
}

// shouldDropBackendPath filters high-churn local build/cache paths that can flood
// watcher buffers without contributing useful index updates.
func shouldDropBackendPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	p := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	if strings.Contains(p, "/.gocache/") || strings.HasSuffix(p, "/.gocache") {
		return true
	}
	if strings.Contains(p, "/.gotmp/") || strings.HasSuffix(p, "/.gotmp") {
		return true
	}
	return false
}

// dropsAtIngress applies the hub's hard drops to a backend's absolute path, so
// generated .rhizome state and configured vault-local index databases never
// occupy the backend's bounded buffer. Backends call it from their own goroutine.
func (h *Hub) dropsAtIngress(abs string) bool {
	if shouldDropBackendPath(abs) {
		return true
	}
	rel, err := h.vault.RelStrict(filepath.Clean(abs))
	return err == nil && h.ShouldDropVaultRelPath(rel.String())
}

// ShouldDropVaultRelPath reports whether rel belongs to hard-dropped internals,
// Rhizome-owned runtime outputs, or this hub's configured vault-local index
// database and SQLite sidecars.
func (h *Hub) ShouldDropVaultRelPath(rel string) bool {
	if ShouldDropVaultRelPath(rel) {
		return true
	}
	if h == nil {
		return false
	}
	if excluded := h.excludedRelPaths.Load(); excluded != nil {
		return MatchesExcludedRelPath(*excluded, rel)
	}
	return false
}

// ShouldDropVaultRelPath reports whether a vault-relative path belongs to
// excluded VCS/tooling internals or Rhizome-owned runtime/generated outputs
// that must never trigger live watcher or validation churn. Authored vault
// files and authored .rhizome assets (config, ignore, workflows, ownership,
// ontology, query-recipes, tasks, views, modules, repair-journal) are admitted
// regardless of extension.
func ShouldDropVaultRelPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	rel := filepath.ToSlash(filepath.Clean(path))
	p := strings.ToLower(rel)
	// Git metadata is never vault content, even when a .rhizome/ignore file
	// replaces the default ignores; a periodic fetch would otherwise refresh
	// every open view.
	if hasPathSegment(p, ".git") || hasPathSegment(p, ".claude") || hasPathSegment(p, "node_modules") {
		return true
	}
	if !hasPathSegment(p, ".rhizome") {
		return false
	}
	rest, ok := strings.CutPrefix(p, ".rhizome/")
	if !ok || rest == "" {
		return true
	}
	if isRhizomeOwnedOutput(rest) {
		return true
	}
	// Admit authored top-level config/governance files and authored asset
	// subtrees without filtering by file extension.
	switch rest {
	case "config.yml", "ignore", "workflows.yml", "source-ownership.yml":
		return false
	}
	for _, prefix := range []string{
		"ontology",
		"query-recipes",
		"tasks",
		"views",
		"modules",
		"repair-journal",
	} {
		if rest == prefix || strings.HasPrefix(rest, prefix+"/") {
			return false
		}
	}
	return true
}

func isRhizomeOwnedOutput(rest string) bool {
	parts := strings.Split(rest, "/")
	for _, part := range parts {
		if strings.HasPrefix(part, ".") {
			return true
		}
		for _, suffix := range []string{".tmp", ".lock", ".previous"} {
			if strings.HasSuffix(part, suffix) {
				return true
			}
		}
	}
	base := parts[len(parts)-1]
	for _, suffix := range []string{
		".sqlite",
		".sqlite-wal",
		".sqlite-shm",
		".sqlite-journal",
		".db-wal",
		".db-shm",
		".db-journal",
	} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	head := parts[0]
	switch {
	case head == "diagnostics", head == "cache", head == "agent", head == "worktrees", head == "bin", head == "logs", head == "logs.d":
		return true
	case strings.HasPrefix(head, "db"), strings.HasPrefix(head, "runtime"), strings.HasPrefix(head, "index."):
		return true
	case head == "serve-dev.json", head == "live-epochs.jsonl", head == "generated-files.yml":
		return true
	}
	// Module binding runtime receipts (modules/<module>/bindings/index-receipt.json).
	if len(parts) == 4 && parts[0] == "modules" && parts[2] == "bindings" && parts[3] == "index-receipt.json" {
		return true
	}
	return false
}

func hasPathSegment(path, segment string) bool {
	path = strings.Trim(path, "/")
	if path == "" || segment == "" {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == segment {
			return true
		}
	}
	return false
}
