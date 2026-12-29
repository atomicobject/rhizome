package application

import (
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/answer"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
)

// DedupeCanonicalSources preserves the first ranked occurrence of each source
// and folds later evidence into it. Adapters therefore cannot expose multiple
// presentation rows for one canonical source identity.
func DedupeCanonicalSources(results []search.RankedResult) []search.RankedResult {
	resolver := newCanonicalSourceResolver(results)
	out := make([]search.RankedResult, 0, len(results))
	indexes := make(map[string]int, len(results))
	for _, result := range results {
		key := resolver.key(result)
		if index, ok := indexes[key]; ok {
			out[index].Candidate = mergeCanonicalCandidate(out[index].Candidate, result.Candidate)
			if result.FinalScore > out[index].FinalScore {
				out[index].FinalScore = result.FinalScore
			}
			continue
		}
		indexes[key] = len(out)
		out = append(out, result)
	}
	return out
}

type canonicalSourceResolver struct {
	realModules       map[string]struct{}
	symbolTarget      map[string]string
	headingTarget     map[string]*search.RankedResult
	ambiguousHeadings map[string]struct{}
}

// newCanonicalSourceResolver handles two cross-lane identity aliases without
// collapsing distinct entities:
//   - a rolled-up code module carrying a borrowed symbol FQN aliases to the
//     unique non-module symbol with the same (FQN, Path) unless a real empty-FQN
//     module or conflicting rolled-up FQNs claim that module anchor;
//   - a bare lexical doc_section Markdown heading aliases to the unique
//     ontology-backed heading at the exact same note path and source locator.
func newCanonicalSourceResolver(results []search.RankedResult) *canonicalSourceResolver {
	var hasRolledModule, hasBareDocSection bool
	for _, result := range results {
		if isRolledUpModule(result) {
			hasRolledModule = true
		}
		if search.IsBareDocSectionCandidate(result.Candidate) {
			hasBareDocSection = true
		}
		if hasRolledModule && hasBareDocSection {
			break
		}
	}
	if !hasRolledModule && !hasBareDocSection {
		return nil
	}
	r := &canonicalSourceResolver{}
	if hasRolledModule {
		r.realModules = make(map[string]struct{})
		r.symbolTarget = make(map[string]string)
	}
	if hasBareDocSection {
		r.headingTarget = make(map[string]*search.RankedResult)
		r.ambiguousHeadings = make(map[string]struct{})
	}
	rolledModuleFQN := make(map[string]string)
	for _, result := range results {
		if hasBareDocSection && search.IsOntologyHeadingCandidate(result.Candidate) {
			locator := search.MarkdownHeadingLocator(*result.NodeRef)
			id := CanonicalSourceIdentity(result)
			if existing, ok := r.headingTarget[locator]; !ok {
				copyResult := result
				r.headingTarget[locator] = &copyResult
			} else if CanonicalSourceIdentity(*existing) != id {
				r.ambiguousHeadings[locator] = struct{}{}
			}
		}
		if !hasRolledModule {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(result.Kind), "module") {
			if id := canonicalAnchorID(result); id != "" {
				fqn := strings.TrimSpace(result.FQN)
				if fqn == "" {
					r.realModules[id] = struct{}{}
				} else if existing, ok := rolledModuleFQN[id]; !ok {
					rolledModuleFQN[id] = fqn
				} else if existing != fqn {
					// Multiple distinct symbol FQNs rolled up onto the same module
					// anchor must keep the module anchor key so they merge with
					// each other instead of splitting across keys.
					r.realModules[id] = struct{}{}
				}
			}
			continue
		}
		fqn := strings.TrimSpace(result.FQN)
		path := strings.TrimSpace(result.Path)
		if fqn == "" || path == "" {
			continue
		}
		fp := fqn + "\x00" + path
		id := CanonicalSourceIdentity(result)
		if existing, ok := r.symbolTarget[fp]; !ok {
			r.symbolTarget[fp] = id
		} else if existing != id {
			r.symbolTarget[fp] = ""
		}
	}
	return r
}

func (r *canonicalSourceResolver) key(result search.RankedResult) string {
	key := CanonicalSourceIdentity(result)
	if r == nil {
		return key
	}
	if len(r.headingTarget) > 0 && search.IsBareDocSectionCandidate(result.Candidate) {
		locator := search.MarkdownHeadingLocator(*result.NodeRef)
		if _, ambiguous := r.ambiguousHeadings[locator]; !ambiguous {
			if target := r.headingTarget[locator]; target != nil && search.SameMarkdownHeading(result.Candidate, target.Candidate) {
				return CanonicalSourceIdentity(*target)
			}
		}
	}
	if len(r.symbolTarget) == 0 || !isRolledUpModule(result) {
		return key
	}
	if id := canonicalAnchorID(result); id != "" {
		if _, ok := r.realModules[id]; ok {
			return key
		}
	}
	fp := strings.TrimSpace(result.FQN) + "\x00" + strings.TrimSpace(result.Path)
	if target := r.symbolTarget[fp]; target != "" {
		return target
	}
	return key
}

func isRolledUpModule(result search.RankedResult) bool {
	return strings.EqualFold(strings.TrimSpace(result.Kind), "module") &&
		strings.TrimSpace(result.FQN) != "" &&
		strings.TrimSpace(result.Path) != ""
}

func mergeCanonicalCandidate(primary, secondary search.Candidate) search.Candidate {
	if (search.IsBareDocSectionCandidate(primary) && search.IsOntologyHeadingCandidate(secondary) && search.SameMarkdownHeading(primary, secondary)) ||
		(search.IsOntologyHeadingCandidate(primary) && search.IsBareDocSectionCandidate(secondary) && search.SameMarkdownHeading(secondary, primary)) {
		return search.MergeMarkdownHeadingCandidate(primary, secondary)
	}
	merged := search.MergeCandidate(primary, secondary)
	if strings.EqualFold(strings.TrimSpace(primary.Kind), "module") && strings.EqualFold(strings.TrimSpace(secondary.Kind), "module") {
		primaryFQN := strings.TrimSpace(primary.FQN)
		secondaryFQN := strings.TrimSpace(secondary.FQN)
		switch {
		case primaryFQN == "":
			merged.Symbol = primary.Symbol
			merged.Title = primary.Title
			merged.FQN = ""
		case secondaryFQN == "":
			merged.Symbol = secondary.Symbol
			merged.Title = secondary.Title
			merged.FQN = ""
		case primaryFQN != secondaryFQN:
			// Two distinct symbols rolled up onto the same module anchor: the
			// combined hit represents the module as a whole, so clear the
			// single-symbol FQN before downstream CanonicalizeSources runs.
			if base := filepath.Base(strings.TrimSpace(merged.Path)); base != "" && base != "." {
				merged.Symbol = base
				merged.Title = base
			}
			merged.FQN = ""
		}
	}
	return merged
}

func isWholeNoteResult(result search.RankedResult) bool {
	return result.Type == "note" && result.Owner.String() != "" &&
		(result.NodeRef == nil || result.NodeRef.Kind == "" || result.NodeRef.Kind == ontology.NodeKindNote)
}

// CanonicalizeSources coalesces whole-note chunks by their owner and then
// removes duplicate canonical sources. Section and embedded nodes keep their
// distinct authored identities while lexical doc_section hits merge with their
// matching ontology heading. It preserves the earliest rank while retaining
// the best score and all deterministic evidence facts.
func CanonicalizeSources(results []search.RankedResult) []search.RankedResult {
	out := make([]search.RankedResult, 0, len(results))
	noteIndexes := make(map[string]int)
	for _, result := range results {
		if !isWholeNoteResult(result) {
			out = append(out, result)
			continue
		}
		owner := result.Owner.String()
		if index, ok := noteIndexes[owner]; ok {
			bestScore := out[index].FinalScore
			out[index].Candidate = search.MergeCandidate(out[index].Candidate, result.Candidate)
			if result.FinalScore > bestScore {
				out[index].FinalScore = result.FinalScore
			}
			continue
		}
		noteIndexes[owner] = len(out)
		out = append(out, result)
	}
	return DedupeCanonicalSources(out)
}

func canonicalAnchorID(result search.RankedResult) string {
	if result.NodeRef != nil && result.NodeRef.Kind != "" && result.NodeRef.Kind != "NOTE" {
		return ""
	}
	if id := strings.TrimSpace(result.AnchorID); id != "" {
		return id
	}
	switch result.Handle.Kind {
	case knowledge.KindAnchor, knowledge.KindCodeChunk:
		if id := strings.TrimSpace(result.Handle.ID); id != "" {
			return id
		}
	}
	if result.Owner.Kind == knowledge.KindAnchor {
		if id := strings.TrimSpace(result.Owner.ID); id != "" {
			return id
		}
	}
	return ""
}

func CanonicalSourceIdentity(result search.RankedResult) string {
	if result.NodeRef != nil && result.NodeRef.Kind != "" && result.NodeRef.Kind != "NOTE" {
		return strings.Join([]string{"node", result.NodeRef.NotePath, result.NodeRef.NodeID, result.NodeRef.Fragment, result.NodeRef.Structural}, "\x00")
	}
	if anchorID := canonicalAnchorID(result); anchorID != "" {
		return "anchor\x00" + anchorID
	}
	if result.FQN != "" {
		return strings.Join([]string{"fqn", result.FQN, result.Path}, "\x00")
	}
	if result.Path != "" {
		return "path\x00" + result.Path
	}
	if handle := result.Handle.String(); handle != "" {
		return "handle\x00" + handle
	}
	return "title\x00" + result.Title
}

func resultTieKey(result search.RankedResult) string {
	return strings.Join([]string{CanonicalSourceIdentity(result), result.Symbol, result.Granularity, result.Handle.String()}, "\x00")
}

func resultIdentity(result search.RankedResult) string {
	if result.NodeRef != nil {
		return strings.Join([]string{"node", result.NodeRef.NotePath, result.NodeRef.NodeID, result.NodeRef.Fragment, result.NodeRef.Structural}, "\x00")
	}
	if anchorID := canonicalAnchorID(result); anchorID != "" {
		return "anchor\x00" + anchorID
	}
	if result.FQN != "" {
		return strings.Join([]string{"fqn", result.FQN, result.Path}, "\x00")
	}
	if result.Path != "" {
		return "path\x00" + result.Path
	}
	if handle := result.Handle.String(); handle != "" {
		return "handle\x00" + handle
	}
	return ""
}

func itemIdentity(item answer.Item) string {
	if item.NodeRef != nil {
		return strings.Join([]string{"node", item.NodeRef.NotePath, item.NodeRef.NodeID, item.NodeRef.Fragment, item.NodeRef.StructuralFingerprint}, "\x00")
	}
	if anchorID := strings.TrimSpace(item.AnchorID); anchorID != "" {
		return "anchor\x00" + anchorID
	}
	if item.FQN != "" {
		return strings.Join([]string{"fqn", item.FQN, item.Path}, "\x00")
	}
	return "path\x00" + item.Path
}
