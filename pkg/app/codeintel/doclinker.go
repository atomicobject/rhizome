package codeintel

import (
	"context"
	"fmt"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type DocLinker struct {
	cache    *obsidian.NotePathCache
	includes []string
	excludes []string
}

// WithIncludes returns a copy of l that restricts code-to-note links and
// candidate link inputs to code paths matching at least one include glob
// (such as code.scan). When empty, all non-excluded paths are eligible.
func (l *DocLinker) WithIncludes(includes []string) *DocLinker {
	if l == nil {
		return nil
	}
	cp := *l
	cp.includes = append([]string(nil), includes...)
	return &cp
}

// WithExcludes returns a copy of l that suppresses code-to-note links and
// candidate link inputs for code paths matching any exclude glob (code.ignore).
func (l *DocLinker) WithExcludes(excludes []string) *DocLinker {
	if l == nil {
		return nil
	}
	cp := *l
	cp.excludes = append([]string(nil), excludes...)
	return &cp
}

// NewDocLinkerFromNotePaths builds a DocLinker from an already-discovered,
// canonical note path snapshot. It does no filesystem discovery, so unified
// indexing can reuse its single ownership walk rather than starting a second
// note scan just to resolve code→note references. Every supplied path must be
// a canonical vault-relative NotePath; authored extension and casing are kept
// exactly as supplied.
//
// When store is available, only aliases for the supplied paths participate in
// resolution. This prevents stale or currently non-note ownership from
// becoming coderef destinations during a transition.
func NewDocLinkerFromNotePaths(notePaths []paths.NotePath, store *semdb.Store) (*DocLinker, error) {
	aliases, err := notemeta.LoadAliasMap(context.Background(), store)
	if err != nil {
		return nil, fmt.Errorf("load note aliases: %w", err)
	}
	return NewDocLinkerFromNotePathsAndAliases(notePaths, aliases)
}

// NewDocLinkerFromNotePathsAndAliases builds a DocLinker from canonical note
// paths and an explicit alias map (for example, post-commit or post-delta
// aliases so same-batch alias updates resolve immediately). Only aliases for
// the supplied notePaths participate in resolution.
func NewDocLinkerFromNotePathsAndAliases(notePaths []paths.NotePath, aliasesByPath map[string][]string) (*DocLinker, error) {
	canonicalPaths := make([]string, 0, len(notePaths))
	allowedPaths := make(map[string]struct{}, len(notePaths))
	for _, notePath := range notePaths {
		canonical, err := paths.CleanNotePath(notePath.String())
		if err != nil {
			return nil, fmt.Errorf("validate supplied note path %q: %w", notePath, err)
		}
		if canonical != notePath {
			return nil, fmt.Errorf("supplied note path %q is not canonical", notePath)
		}
		if _, duplicate := allowedPaths[canonical.String()]; duplicate {
			continue
		}
		allowedPaths[canonical.String()] = struct{}{}
		canonicalPaths = append(canonicalPaths, canonical.String())
	}

	filtered := aliasesForPaths(aliasesByPath, allowedPaths)
	return &DocLinker{cache: obsidian.BuildNotePathCacheWithAliases(canonicalPaths, filtered)}, nil
}

func aliasesForPaths(aliasesByPath map[string][]string, allowedPaths map[string]struct{}) map[string][]string {
	if len(aliasesByPath) == 0 || len(allowedPaths) == 0 {
		return nil
	}
	filtered := make(map[string][]string, len(aliasesByPath))
	for notePath, aliases := range aliasesByPath {
		if _, allowed := allowedPaths[notePath]; !allowed {
			continue
		}
		filtered[notePath] = append([]string(nil), aliases...)
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func (l *DocLinker) LinksForCode(path string, content []byte, fc codeanchor.FileContext) []codeanchor.DocLink {
	links, _ := l.LinksAndInputsForCode(path, content, fc)
	return links
}

// LinksAndInputsForCode scans path once, returning pair-grouped code-to-note
// DocLinks with occurrence metadata in MetaJSON plus normalized candidate
// lookup keys for all comment references (resolved or unresolved).
func (l *DocLinker) LinksAndInputsForCode(path string, content []byte, fc codeanchor.FileContext) ([]codeanchor.DocLink, []string) {
	if l == nil {
		return nil, nil
	}
	if len(l.includes) > 0 {
		if !coderefs.MatchesConfig(path, coderefs.NewConfig(true, l.includes, l.excludes), nil) {
			return nil, nil
		}
	} else if coderefs.MatchesExcludes(path, l.excludes) {
		return nil, nil
	}
	// Coderef scanning is resolver-backed, so every emitted doc link points to a
	// real normalized note path. The FileContext argument is reserved for future
	// code-anchor-aware links; do not infer note targets from it here.
	refs, inputKeys, err := coderefs.ScanFileWithInputs(path, content, l.cache)
	if err != nil {
		return nil, nil
	}
	if len(refs) == 0 {
		return nil, inputKeys
	}
	type groupedNoteRefs struct {
		dstPath     string
		lang        string
		firstSnip   string
		occurrences []codeanchor.CodeNoteRefOccurrence
	}
	order := make([]string, 0, len(refs))
	byDst := make(map[string]*groupedNoteRefs, len(refs))
	for _, r := range refs {
		dstPath := string(paths.NormalizeNotePath(r.Target))
		if dstPath == "" {
			continue
		}
		g, ok := byDst[dstPath]
		if !ok {
			g = &groupedNoteRefs{
				dstPath:   dstPath,
				lang:      r.Language,
				firstSnip: r.Snippet,
			}
			byDst[dstPath] = g
			order = append(order, dstPath)
		} else if g.lang == "" && r.Language != "" {
			g.lang = r.Language
		}
		g.occurrences = append(g.occurrences, codeanchor.CodeNoteRefOccurrence{
			Line:      r.Line,
			Kind:      string(r.Kind),
			Fragment:  r.Fragment,
			RawTarget: r.RawTarget,
			Snippet:   r.Snippet,
		})
	}
	if len(order) == 0 {
		return nil, inputKeys
	}
	ts := time.Now().Unix()
	out := make([]codeanchor.DocLink, 0, len(order))
	for _, dstPath := range order {
		g := byDst[dstPath]
		metaJSON, err := codeanchor.EncodeDocLinkOccurrences(g.occurrences)
		if err != nil {
			metaJSON = ""
		}
		out = append(out, codeanchor.DocLink{
			SrcType:   "code",
			SrcPath:   path,
			DstKind:   "note",
			DstPath:   g.dstPath,
			Lang:      g.lang,
			Snippet:   g.firstSnip,
			MetaJSON:  metaJSON,
			UpdatedAt: ts,
		})
	}
	return out, inputKeys
}

func (l *DocLinker) LinksForNote(note codeanchor.Note) []codeanchor.DocLink {
	return nil
}
