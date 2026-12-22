package ontology

import (
	"context"
	"errors"
	"maps"

	"github.com/atomicobject/rhizome/pkg/notemeta"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// NoteTypesChange reports whether any edited source resolves to a different root
// type than its published one.
func NoteTypesChange(ctx context.Context, store *semdb.Store, vaultRoot string, edited []notemeta.NoteSourceSnapshot) (bool, error) {
	schema, err := ontoschema.LoadSchema(vaultRoot)
	if err != nil {
		if errors.Is(err, ontoschema.ErrNoOntologyFiles) {
			return false, nil
		}
		return true, nil // the sync reports an unreadable schema
	}
	paths := make([]string, len(edited))
	for i, source := range edited {
		paths[i] = source.NotePathString()
	}
	published, err := store.OntologyTypesByPaths(ctx, paths)
	if err != nil {
		return false, err
	}
	for _, source := range edited {
		doc, err := projectNoteSource(source)
		if err != nil {
			return false, err
		}
		typeName := ""
		if assessment := resolveNoteAssessment(doc, schema); assessment != nil {
			typeName = assessment.ResolvedType
		}
		if typeName != published[doc.Path].TypeName {
			return true, nil
		}
	}
	return false, nil
}

// keepsOntologyDependenciesBatch reports whether every changed note was
// assessed, and no assessed note changed what the rest of the vault reads from it.
func keepsOntologyDependenciesBatch(changed []string, states map[string]semdb.OntologyNoteStateRow, priorEdges []semdb.OntologyEdgeRow, edited []noteSyncResult) bool {
	editedByPath := make(map[string]noteSyncResult, len(edited))
	for _, res := range edited {
		editedByPath[res.path] = res
	}
	for _, p := range changed {
		if _, ok := editedByPath[p]; !ok {
			return false
		}
	}
	// Other notes consume the resolved root type and the presence of an
	// inverse relation, even when an occurrence moves within an edited note.
	type relation struct {
		name, target, targetType string
	}
	priorByPath := make(map[string]map[relation]bool, len(edited))
	for p := range editedByPath {
		priorByPath[p] = map[relation]bool{}
	}
	for _, edge := range priorEdges {
		if set, ok := priorByPath[edge.SrcPath]; ok && edge.Structural {
			set[relation{edge.RelationName, edge.DstPath, edge.DstType}] = true
		}
	}
	for p, res := range editedByPath {
		prior, ok := states[p]
		if !ok || res.assessment == nil || res.assessment.ResolvedType != prior.ResolvedType {
			return false
		}
		after := map[relation]bool{}
		for _, edge := range res.edges {
			if edge.SrcPath != p {
				return false
			}
			if edge.Structural {
				after[relation{edge.RelationName, edge.DstPath, edge.DstType}] = true
			}
		}
		if !maps.Equal(priorByPath[p], after) {
			return false
		}
	}
	return true
}
