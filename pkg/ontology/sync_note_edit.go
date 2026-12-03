package ontology

import (
	"maps"

	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func keepsOntologyDependencies(path string, states map[string]semdb.OntologyNoteStateRow, priorEdges []semdb.OntologyEdgeRow, edited []noteSyncResult) bool {
	prior, ok := states[path]
	if !ok || len(edited) != 1 || edited[0].path != path || edited[0].assessment.ResolvedType != prior.ResolvedType {
		return false
	}

	// Other notes consume the resolved root type and the presence of an
	// inverse relation, even when an occurrence moves within the edited note.
	type relation struct {
		name, target, targetType string
	}
	before := map[relation]bool{}
	for _, edge := range priorEdges {
		if edge.SrcPath == path && edge.Structural {
			before[relation{edge.RelationName, edge.DstPath, edge.DstType}] = true
		}
	}
	after := map[relation]bool{}
	for _, edge := range edited[0].edges {
		if edge.SrcPath != path {
			return false
		}
		if edge.Structural {
			after[relation{edge.RelationName, edge.DstPath, edge.DstType}] = true
		}
	}
	return maps.Equal(before, after)
}
