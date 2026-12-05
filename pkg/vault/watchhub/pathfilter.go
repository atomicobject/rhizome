package watchhub

import (
	"path/filepath"
	"strings"
)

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

// isNoisyInternalPath filters high-churn local build/cache paths that can flood
// watcher buffers without contributing useful index updates.
func isNoisyInternalPath(path string) bool {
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
	// Worktree-local Go build cache can generate extreme event volume.
	if strings.Contains(p, "/worktrees/") && strings.Contains(p, "/.gocache/") {
		return true
	}
	return false
}

func shouldDropBackendPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	p := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	if isNoisyInternalPath(p) {
		return true
	}
	return false
}

// dropsAtIngress applies the hub's hard drops to a backend's absolute path, so
// generated .rhizome state such as the index database never occupies the
// backend's bounded buffer. Backends call it from their own goroutine.
func (h *Hub) dropsAtIngress(abs string) bool {
	if shouldDropBackendPath(abs) {
		return true
	}
	rel, err := h.vault.RelStrict(filepath.Clean(abs))
	return err == nil && ShouldDropVaultRelPath(rel.String())
}

func shouldDropVaultRelPath(path string) bool {
	return ShouldDropVaultRelPath(path)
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
	}
	base := parts[len(parts)-1]
	for _, suffix := range []string{
		".tmp",
		".lock",
		".previous",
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
