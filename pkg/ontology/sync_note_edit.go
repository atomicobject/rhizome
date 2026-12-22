package ontology

import (
	"maps"

	semdb "github.com/atomicobject/rhizome/pkg/store"
)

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
