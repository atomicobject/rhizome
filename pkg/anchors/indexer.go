package codeanchor

// Docs:
// - [Code anchors (Hub)](docs/hubs/Code anchors (Hub).md)
// - [Code anchors - matching + scopes](docs/reference/analysis/code-anchors-matching-scopes.md)

import (
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/codefile"
	"github.com/atomicobject/rhizome/pkg/paths"
)

var defaultLangExts = map[Lang][]string{
	LangPy:  {".py"},
	LangGo:  {".go"},
	LangTS:  codefile.TypeScriptJavaScriptExtensions(),
	LangCs:  {".cs"},
	LangPhp: {".php"},
}

// LangForPath returns the language a code file is indexed as, from its extension.
func LangForPath(path string) (Lang, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	for lang, exts := range defaultLangExts {
		for _, candidate := range exts {
			if candidate == ext {
				return lang, true
			}
		}
	}
	return "", false
}

// IndexerVersion is a hash/version string that changes when indexer logic changes.
// Bump this when indexer output format or behavior changes significantly.
//
// v1.16.0 refreshes code artifacts and external evidence left stale by
// older live publication paths that advanced freshness before later writes.
// v1.17.0 renames Python modules under named source roots, which were never
// stripped (src.pkg.mod became pkg.mod), and stops stripping a root matched
// inside another folder name (tools/mysrc/pkg/mod stays tools.mysrc.pkg.mod).
// v1.18.0 repairs code-to-note links omitted by live structural publication.
// v1.19.0 persists occurrence-level code-to-note references in doc_links.meta_json
// and candidate lookup keys in code_link_inputs.
// v1.20.0 recovers valid TypeScript/TSX files affected by tree-sitter-typescript
// v0.23.2 grammar quirks so previously errored files publish trusted symbols and refs.
// v1.21.0 corrects stored code-to-note reference lines that drifted after a
// multi-line string.
const IndexerVersion = "v1.21.0"

// NoteIndexerVersion is a hash/version string that changes when note indexing logic changes.
// Bump this when note parsing or section extraction behavior changes.
// v1.1.0 rebuilds note anchors with the shared exact frontmatter boundary.
// v1.2.0 re-ingests notes so anchor labels that several notes define with
// different selectors go to the note with the smallest path, and re-extracts
// doc sections now that an ATX heading needs a space, tab, or line end after
// its hashes, so a line-start tag such as #todo stays body text.
// v1.3.0 re-extracts doc sections now that a list item keeps its own block ID
// instead of also naming the section around it.
// v1.4.0 re-extracts doc sections that a code fence on a list marker line, or
// inline code that starts with three backticks, used to hide.
// v1.5.0 re-extracts doc sections now that a section with a block ID that an
// earlier section has keeps its own identity.
const NoteIndexerVersion = "v1.5.0"

// ReverseIndexVersion is a hash/version string that changes when reverse-index
// persistence or lookup behavior changes.
const ReverseIndexVersion = "v1.3.0"

// LanguageIndexer extracts FileSummary data for a single language.
type LanguageIndexer interface {
	IndexFile(content []byte, path paths.CodePathRef) (FileSummary, error)
	Lang() Lang
}

// ModuleMetadataInvalidator lets lifecycle owners invalidate language-specific
// module-resolution metadata after filesystem changes.
type ModuleMetadataInvalidator interface {
	InvalidateModuleMetadata(path string)
}

// ReverseIndexFallbackProvider supplies language-specific reverse-index fallbacks.
// Implementations should return ref-only fallbacks for def-delta rebuilds.
type ReverseIndexFallbackProvider interface {
	ReverseIndexFallbacks(deltas DefDeltas) []ReverseIndexFallback
}

// ReverseIndexFallback provides a fallback ref and optional path/module scope filters.
type ReverseIndexFallback struct {
	Ref          SymbolRef
	PathFilter   func(path string) bool
	ScopeModules []string
	BareOnly     bool
}
