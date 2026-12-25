package ontology

import (
	"encoding/json"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// ResolveLinkValue resolves an authored link value to its note. A Markdown link
// is relative to the note that holds it. A wikilink or plain name is not.
func ResolveLinkValue(cache *obsidian.NotePathCache, raw, fromPath string) (obsidian.ResolvedNoteTarget, bool) {
	if target, ok := markdownsyntax.MarkdownLinkValue(raw); ok {
		return cache.ResolveMdLinkTarget(target, fromPath)
	}
	return cache.ResolveNoteTarget(UnwrapLinkValue(raw))
}

func ontologyLinkTargetResolver(cache *obsidian.NotePathCache, resolveType func(string) string) OntologyLinkTargetResolver {
	if cache == nil {
		return nil
	}
	return OntologyLinkTargetResolverFunc(func(field *ontoschema.Field, targetInput, fromPath string) (OntologyLinkTarget, bool) {
		target, ok := ResolveLinkValue(cache, targetInput, fromPath)
		if !ok {
			return OntologyLinkTarget{}, false
		}
		targetType := ""
		if resolveType != nil {
			targetType = strings.TrimSpace(resolveType(target.Path))
		}
		ref := NodeRef{
			NotePath:  target.Path,
			Fragment:  target.Fragment,
			TypeName:  targetType,
			Kind:      NodeKindNote,
			StartByte: 0,
			EndByte:   0,
		}
		refJSON, err := json.Marshal(ref)
		if err != nil {
			return OntologyLinkTarget{}, false
		}
		return OntologyLinkTarget{
			NotePath:      ref.NotePath,
			TypeName:      ref.TypeName,
			NodeID:        OntologyNodeID(ref),
			RefJSON:       string(refJSON),
			SourceLocator: NodeSourceLocator(ref),
		}, true
	})
}
