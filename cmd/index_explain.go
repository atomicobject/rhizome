package cmd

// rzm index --explain <path>: indexing diagnostic (SPEC-0064 US2). Reports the
// deciding ignore rule and the path's note or code ownership instead of
// indexing.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// runIndexExplain resolves input against the vault root and reports the path's
// actual fate: the ignore rule that decides its visibility, then whether the
// note ownership rules indexing uses make it a note, code, or neither. Pure
// pattern evaluation: the path does not need to exist.
func runIndexExplain(w io.Writer, vaultDef obsidian.VaultDefinition, input string) error {
	vaultRoot := vaultDef.BasePath()
	relPath, isDir, err := resolveExplainPath(vaultRoot, input)
	if err != nil {
		return err
	}
	if !isDir && ignore.IsSystemContextPath(relPath) {
		if ignore.IsDefaultInfrastructurePath(relPath) {
			fmt.Fprintf(w, "%s: ignored\n", relPath)
			fmt.Fprintln(w, "  ignored by built-in infrastructure boundary")
			return nil
		}
		matcher := obsidian.LoadVaultHardIgnoreMatcher(vaultRoot)
		decision := matcher.Explain(relPath, false)
		if decision.Ignored {
			renderIgnoreExplain(w, matcher, relPath, false, "")
			return nil
		}
		fmt.Fprintf(w, "%s: indexed\n", relPath)
		fmt.Fprintln(w, "  system CONTEXT.md bypasses notes includes/excludes")
		return nil
	}
	matcher := obsidian.LoadVaultIgnoreMatcher(vaultRoot, vaultDef.Excludes)
	if isDir || matcher.Explain(relPath, false).Ignored {
		renderIgnoreExplain(w, matcher, relPath, isDir, "")
		return nil
	}
	verdict, detail, err := explainOwnership(vaultDef, relPath)
	if err != nil {
		return err
	}
	renderIgnoreExplain(w, matcher, relPath, false, verdict)
	fmt.Fprintf(w, "  %s\n", detail)
	return nil
}

// explainOwnership classifies relPath with the selector discovery and indexing
// use, and returns the verdict and one line saying why.
func explainOwnership(vaultDef obsidian.VaultDefinition, relPath string) (string, string, error) {
	vaultRoot := vaultDef.BasePath()
	formats, err := newNoteFormatRuntime()
	if err != nil {
		return "", "", err
	}
	registry := formats.Registry()
	selector, err := noteownership.CompileSelector(noteownership.SelectorInput{
		VaultDefinition: vaultDef,
		Registry:        registry,
		CodeRoots:       []paths.AbsPath{paths.AbsPath(vaultRoot)},
		CodeLanguage: func(ref paths.CodePathRef) codeanchor.Lang {
			lang, _ := codeanchor.LangForPath(ref.Rel.String())
			return lang
		},
	})
	if err != nil {
		return "", "", err
	}
	selection, err := selector.Select(paths.RelPath(relPath))
	if err != nil {
		return "", "", err
	}
	switch selection.Owner {
	case notediscovery.Note:
		return "indexed", fmt.Sprintf("indexed as a note (%s)", selection.Provider), nil
	case notediscovery.Code:
		line, indexed := explainCode(vaultRoot, relPath, selection.Language)
		if indexed {
			return "indexed", line, nil
		}
		return "not indexed", line, nil
	}
	provider, found := registry.ProviderForPath(paths.RelPath(relPath))
	switch {
	case !selection.Eligible:
		return "not indexed", "not a note: hidden and dependency folders are skipped unless a notes.includes entry names a path inside them", nil
	case !found:
		return "not indexed", fmt.Sprintf("not indexed: no note format or code language reads %q files", filepath.Ext(relPath)), nil
	case provider.Descriptor().OwnershipPolicy == noteformat.OwnershipExplicitInclude:
		return "not indexed", fmt.Sprintf("not a note: %s files become notes only where notes.includes names their extension (for example %q)", provider.Descriptor().ID, "**/*"+strings.ToLower(filepath.Ext(relPath))), nil
	default:
		return "not indexed", fmt.Sprintf("not a note: outside notes.includes in .rhizome/config.yml (%s)", strings.Join(vaultDef.Includes, ", ")), nil
	}
}

// explainCode reports whether a code file is indexed as code, and otherwise
// which setting keeps it out and how to change it.
//
// Docs: [[init-starter-workflow#^SPEC-0038-US9-AC3]]
func explainCode(vaultRoot, relPath string, lang codeanchor.Lang) (string, bool) {
	resolvedConfig, err := repoconfig.Load(vaultRoot)
	if err != nil {
		return fmt.Sprintf("not indexed as code: .rhizome/config.yml could not be read: %v", err), false
	}
	cfg := resolvedConfig.Code
	name := codeLanguageName(lang)
	roots := cfg.CodeRoots()
	switch {
	case !cfg.Enabled:
		return fmt.Sprintf("not indexed as %s code: code indexing is off; run rzm init to turn it on", name), false
	case cfg.AutomaticScope && cfg.LanguageDisabled(lang):
		return fmt.Sprintf("not indexed as %s code: code.disabledLanguages in .rhizome/config.yml turns %s off; remove it there to index this file", name, name), false
	case !underCodeRoots(vaultRoot, relPath, roots):
		return fmt.Sprintf("not indexed as %s code: outside the code folders in .rhizome/config.yml (%s); run rzm init to remove the folder limits", name, strings.Join(roots, ", ")), false
	case cfg.AutomaticScope:
		return fmt.Sprintf("indexed as %s code (code indexing covers the whole repository)", name), true
	default:
		return fmt.Sprintf("indexed as %s code (inside the code folders in .rhizome/config.yml)", name), true
	}
}

// underCodeRoots resolves the configured roots as indexing does, absolute
// roots included, and reports whether relPath sits under one of them.
func underCodeRoots(vaultRoot, relPath string, roots []string) bool {
	resolved, err := indexcore.ResolveCodeRoots(vaultRoot, roots)
	if err != nil {
		return false
	}
	abs := paths.NormalizeAbsPathForCompare(filepath.Join(paths.ResolveSymlinks(vaultRoot).String(), filepath.FromSlash(relPath)))
	for _, root := range resolved {
		root := paths.NormalizeAbsPathForCompare(root.String())
		if abs == root || strings.HasPrefix(abs, root+"/") {
			return true
		}
	}
	return false
}

func codeLanguageName(lang codeanchor.Lang) string {
	switch lang {
	case codeanchor.LangPy:
		return "Python"
	case codeanchor.LangGo:
		return "Go"
	case codeanchor.LangTS:
		return "TypeScript/JavaScript"
	case codeanchor.LangCs:
		return "C#"
	case codeanchor.LangPhp:
		return "PHP"
	}
	return string(lang)
}

// resolveExplainPath converts user input (absolute or vault-root-relative) to
// a vault-root-relative path and decides whether to evaluate it as a directory.
func resolveExplainPath(vaultRoot, input string) (relPath string, isDir bool, err error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", false, fmt.Errorf("--explain requires a path")
	}
	trailingSlash := strings.HasSuffix(input, "/")
	vaultPaths, err := paths.NewVaultPaths(vaultRoot)
	if err != nil {
		return "", false, err
	}
	rel, err := vaultPaths.RelStrict(input)
	if err != nil {
		return "", false, fmt.Errorf("path %q is outside the vault root %s: %w", input, vaultRoot, err)
	}
	if rel.String() == "" {
		return "", false, fmt.Errorf("path %q resolves to the vault root; pass a path inside the vault", input)
	}
	relPath = rel.String()

	isDir = trailingSlash
	if !isDir {
		abs := paths.AbsFromInputWithVaultPaths(vaultPaths, vaultRoot, relPath)
		if info, statErr := os.Stat(abs.String()); statErr == nil && info.IsDir() {
			isDir = true
		}
	}
	return relPath, isDir, nil
}

// renderIgnoreExplain writes the human-readable verdict for relPath. A visible
// path's verdict defaults to "indexed"; callers that classified ownership pass
// their own.
func renderIgnoreExplain(w io.Writer, matcher *ignore.Matcher, relPath string, isDir bool, verdict string) {
	if verdict == "" {
		verdict = "indexed"
	}
	d := matcher.Explain(relPath, isDir)
	if d.Ignored {
		fmt.Fprintf(w, "%s: ignored\n", relPath)
		line := fmt.Sprintf("ignored by %s", formatIgnoreRule(d.Rule))
		if d.IgnoredAncestor != "" && d.IgnoredAncestor != relPath {
			line += fmt.Sprintf(" via ancestor '%s'", d.IgnoredAncestor)
		}
		fmt.Fprintf(w, "  %s\n", line)
		return
	}
	fmt.Fprintf(w, "%s: %s\n", relPath, verdict)
	if d.Boundary != nil {
		fmt.Fprintf(w, "  re-included by %s\n", formatIgnoreRule(d.Boundary))
		return
	}
	fmt.Fprintln(w, "  included (no ignore rule matches)")
}

// formatIgnoreRule renders a RuleRef as e.g. ".gitignore:3 'app/' (gitignore layer)".
func formatIgnoreRule(r *ignore.RuleRef) string {
	if r == nil {
		return "unknown rule"
	}
	switch r.Layer {
	case ignore.LayerDefault:
		return fmt.Sprintf("built-in defaults '%s'", r.Pattern)
	case ignore.LayerConfig:
		return fmt.Sprintf("config excludes '%s'", r.Pattern)
	}
	source := r.Source
	if source == "" {
		if r.Layer == ignore.LayerRhizome {
			source = ".rhizome/ignore"
		} else {
			source = ".gitignore"
		}
	}
	return fmt.Sprintf("%s:%d '%s' (%s layer)", source, r.Line, r.Pattern, r.Layer)
}
