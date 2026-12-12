package retrieval

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/bmatcuk/doublestar/v4"
)

// CodeAnchorRefsRetriever expands note seeds to code anchors by using code-anchor scopes.
//
// This is the "note -> code" counterpart to coderef-driven doc_links ("code -> note").
// It is intentionally conservative (limited fanout, prefers definition-side anchors).
type CodeAnchorRefsRetriever struct {
	Store     *semdb.Store
	VaultPath string

	MaxAnchorsPerNote int
	MaxTargetsPerNote int
	MaxFQNsPerAnchor  int
}

func (r *CodeAnchorRefsRetriever) Name() string { return "code_anchor_refs" }

func (r *CodeAnchorRefsRetriever) Retrieve(ctx context.Context, spec search.QuerySpec) ([]search.Candidate, error) {
	if r.Store == nil || strings.TrimSpace(r.VaultPath) == "" || len(spec.Seeds) == 0 {
		return nil, nil
	}
	vaultPaths, err := paths.NewVaultPaths(r.VaultPath)
	if err != nil || vaultPaths.Root() == "" {
		return nil, nil
	}

	maxAnchorsPerNote := r.MaxAnchorsPerNote
	if maxAnchorsPerNote <= 0 {
		maxAnchorsPerNote = 8
	}
	maxTargetsPerNote := r.MaxTargetsPerNote
	if maxTargetsPerNote <= 0 {
		maxTargetsPerNote = 25
	}
	maxFQNsPerAnchor := r.MaxFQNsPerAnchor
	if maxFQNsPerAnchor <= 0 {
		maxFQNsPerAnchor = 12
	}

	const maxFilesToScanForGlobs = 4000

	var notes []paths.NotePath
	for _, seed := range spec.Seeds {
		switch seed.Kind {
		case knowledge.KindNote, knowledge.KindNoteChunk:
			noteRel, err := vaultPaths.RelNotePathStrict(seed.ID)
			if err != nil || noteRel == "" {
				continue
			}
			notes = append(notes, noteRel)
		}
	}
	if len(notes) == 0 {
		return nil, nil
	}

	merged := make(map[string]search.Candidate)
	for _, note := range notes {
		anchorIDs, err := r.Store.AnchorIDsForNotePath(ctx, note.String())
		if err != nil {
			return nil, err
		}
		if len(anchorIDs) == 0 {
			continue
		}
		if len(anchorIDs) > maxAnchorsPerNote {
			anchorIDs = anchorIDs[:maxAnchorsPerNote]
		}

		anchors, err := r.Store.AnchorsByIDs(ctx, anchorIDs)
		if err != nil {
			return nil, err
		}

		// Prefer more specific anchors first to keep fanout useful.
		sort.SliceStable(anchors, func(i, j int) bool {
			// Symbol-based anchors first, then path/glob.
			score := func(aKind string) int {
				switch strings.ToLower(aKind) {
				case "function", "baseclass", "annotation", "functionuse":
					return 3
				case "path", "glob":
					return 2
				default:
					return 1
				}
			}
			si := score(string(anchors[i].Kind))
			sj := score(string(anchors[j].Kind))
			if si != sj {
				return si > sj
			}
			return anchors[i].Label < anchors[j].Label
		})

		targetsEmitted := 0
		fileModuleEmitted := 0
		emit := func(ref search.SourceRef, label string, score float64) {
			h := knowledge.AnchorHandle(ref.AnchorID)
			c := search.Candidate{
				SourceRef: ref, Handle: h, Owner: h, Type: "anchor",
				Evidence: []search.Evidence{{
					Type: "code_anchor", RawScore: score, Source: "code_anchor_refs",
					Details: map[string]string{
						"seed": note.String(), "label": label, "snippet": "via code anchor: " + label,
					},
				}},
			}
			key := h.String()
			if existing, ok := merged[key]; ok {
				c = search.MergeCandidate(existing, c)
			}
			merged[key] = c
			targetsEmitted++
		}
		for _, a := range anchors {
			if targetsEmitted >= maxTargetsPerNote {
				break
			}

			switch a.Kind {
			case codeanchor.AnchorFunc, codeanchor.AnchorBaseClass, codeanchor.AnchorAnnotation:
				symbolFQNs, _, err := r.Store.AnchorScope(ctx, a.ID)
				if err != nil {
					return nil, err
				}
				if len(symbolFQNs) == 0 {
					continue
				}

				// Limit how many symbols we fan out per anchor.
				if len(symbolFQNs) > maxFQNsPerAnchor {
					symbolFQNs = symbolFQNs[:maxFQNsPerAnchor]
				}

				intelIDs, err := r.Store.IntelAnchorIDsByFQNs(ctx, symbolFQNs)
				if err != nil {
					return nil, err
				}
				intelByID, err := r.Store.IntelAnchorsByIDs(ctx, intelIDs)
				if err != nil {
					return nil, err
				}
				for _, id := range intelIDs {
					if targetsEmitted >= maxTargetsPerNote {
						break
					}
					intel, ok := intelByID[id]
					if !ok {
						continue
					}
					emit(search.SourceRef{
						Path: intel.Path, Title: intel.Symbol, Symbol: intel.Symbol,
						FQN: intel.FQN, Kind: intel.Kind, AnchorID: id, ChunkIndex: -1,
					}, a.Label, 0.7)
				}
			case codeanchor.AnchorPath, codeanchor.AnchorGlob:
				if fileModuleEmitted >= 10 {
					continue
				}
				var files []string
				if a.Kind == codeanchor.AnchorPath {
					files, err = r.Store.FilesByPathPrefix(ctx, a.PathPrefix, 50)
				} else {
					if len(a.Globs) == 0 {
						continue
					}
					files, err = r.Store.ListFiles(ctx, maxFilesToScanForGlobs)
				}
				if err != nil {
					return nil, err
				}
				for _, file := range files {
					if fileModuleEmitted >= 10 || targetsEmitted >= maxTargetsPerNote {
						break
					}
					rel, err := vaultPaths.RelCodeStrict(file)
					if err != nil || rel == "" {
						continue
					}
					if a.Kind == codeanchor.AnchorGlob && !matchesAnchorGlob(a.Globs, file, rel.String()) {
						continue
					}
					id, ok, err := r.Store.IntelModuleAnchorIDByPath(ctx, "", rel.String())
					if err != nil || !ok {
						continue
					}
					name := filepath.Base(file)
					emit(search.SourceRef{
						Path: rel.String(), Title: name, Symbol: name,
						Kind: "module", AnchorID: id, ChunkIndex: -1,
					}, a.Label, 0.5)
					fileModuleEmitted++
				}
			}
		}
	}

	out := make([]search.Candidate, 0, len(merged))
	for _, c := range merged {
		out = append(out, c)
	}
	return out, nil
}

func matchesAnchorGlob(patterns []string, file, rel string) bool {
	for _, pattern := range patterns {
		target := rel
		if filepath.IsAbs(filepath.FromSlash(pattern)) {
			target = filepath.ToSlash(file)
		}
		if ok, _ := doublestar.Match(pattern, target); ok {
			return true
		}
	}
	return false
}
