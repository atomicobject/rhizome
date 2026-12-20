package ontology

import (
	"maps"

	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func keepsOntologyDependencies(path string, states map[string]semdb.OntologyNoteStateRow, priorEdges []semdb.OntologyEdgeRow, edited []noteSyncResult) bool {
	return keepsOntologyDependenciesBatch([]string{path}, states, priorEdges, edited)
}

func keepsOntologyDependenciesBatch(paths []string, states map[string]semdb.OntologyNoteStateRow, priorEdges []semdb.OntologyEdgeRow, edited []noteSyncResult) bool {
	if len(paths) == 0 || len(edited) != len(paths) {
		return false
	}
	editedByPath := make(map[string]noteSyncResult, len(edited))
	for _, res := range edited {
		editedByPath[res.path] = res
	}
	// Other notes consume the resolved root type and the presence of an
	// inverse relation, even when an occurrence moves within an edited note.
	type relation struct {
		name, target, targetType string
	}
	priorByPath := make(map[string]map[relation]bool, len(paths))
	for _, p := range paths {
		priorByPath[p] = map[relation]bool{}
	}
	for _, edge := range priorEdges {
		if set, ok := priorByPath[edge.SrcPath]; ok && edge.Structural {
			set[relation{edge.RelationName, edge.DstPath, edge.DstType}] = true
		}
	}
	for _, p := range paths {
		prior, ok := states[p]
		if !ok {
			return false
		}
		res, ok := editedByPath[p]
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
