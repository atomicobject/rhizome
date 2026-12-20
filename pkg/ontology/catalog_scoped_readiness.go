package ontology

import (
	"encoding/json"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func ontologyScopedSnapshotMaterialized(
	schema *ontoschema.Schema,
	formats noteformat.Runtime,
	snapshot semdb.OntologyReadinessSnapshot,
	verifiedPaths []string,
	checkpoint semdb.OntologyReadinessCheckpoint,
	totalNoteStates int,
	totalAssessments int,
) (bool, error) {
	if schema == nil {
		return true, nil
	}
	verifiedPaths = normalizeStringSet(verifiedPaths)
	verifiedSet := make(map[string]struct{}, len(verifiedPaths))
	for _, p := range verifiedPaths {
		verifiedSet[p] = struct{}{}
	}
	projectablePaths := make([]string, 0, len(snapshot.Metadata))
	metadata := make(map[string]semdb.NoteMetadataRow, len(snapshot.Metadata))
	for _, row := range snapshot.Metadata {
		if _, ok := verifiedSet[row.Path]; !ok {
			return false, nil
		}
		eligible, err := ontologyProjectableMetadataRow(formats, row)
		if err != nil {
			return false, err
		}
		if !eligible {
			continue
		}
		provider, _ := formats.ProviderForPath(paths.RelPath(row.Path))
		descriptor := provider.Descriptor()
		if row.Projection.ProviderVersion != descriptor.ProviderVersion || row.Projection.ProjectionVersion != descriptor.ProjectionVersion || row.Projection.SourceContentHash != row.ContentHash {
			return false, nil
		}
		projectablePaths = append(projectablePaths, row.Path)
		metadata[row.Path] = row
	}
	wasProjectable := 0
	for _, p := range verifiedPaths {
		if entry, ok := checkpoint.Pending[p]; ok && entry.WasProjectable {
			wasProjectable++
		}
	}
	expectedTotal := checkpoint.ProjectableCount - wasProjectable + len(projectablePaths)
	if totalNoteStates != expectedTotal || totalAssessments != expectedTotal {
		return false, nil
	}
	if !ontologyPoliciesMatch(schema, snapshot.TypePolicies) {
		return false, nil
	}
	if len(snapshot.NoteStates) != len(projectablePaths) || len(snapshot.Assessments) != len(projectablePaths) {
		return false, nil
	}
	schemaHash := schema.Hash
	newIssues := make([]ValidationIssue, 0)
	expectedCatalog := make(map[string]catalogWitness, len(projectablePaths))
	expectedOutputs := make(map[string]catalogWitness, len(projectablePaths))
	expectedFields := make(map[string]catalogWitness, len(projectablePaths))
	decodedAssessments := make(map[string]*NoteAssessment, len(projectablePaths))
	for _, p := range projectablePaths {
		assessment, ok := snapshot.Assessments[p]
		if !ok || assessment.SchemaHash != schemaHash || strings.TrimSpace(assessment.AssessmentJSON) == "" {
			return false, nil
		}
		decoded, err := AssessmentFromJSON(assessment.AssessmentJSON)
		if err != nil || decoded == nil || !assessmentRowConsistent(assessment, decoded) || decoded.NotePath != p || decoded.CatalogNodeCount == nil || *decoded.CatalogNodeCount < 0 || decoded.CatalogNodeDigest == "" || decoded.CatalogFieldCount == nil || *decoded.CatalogFieldCount < 0 || decoded.CatalogFieldDigest == "" || decoded.OutputRowCount == nil || *decoded.OutputRowCount < 0 || decoded.OutputRowDigest == "" || decoded.SourceContentHash != metadata[p].ContentHash {
			return false, nil
		}
		expectedOutputs[p] = catalogWitness{Count: *decoded.OutputRowCount, Digest: decoded.OutputRowDigest}
		expectedCatalog[p] = catalogWitness{Count: *decoded.CatalogNodeCount, Digest: decoded.CatalogNodeDigest}
		decodedAssessments[p] = decoded
		expectedFields[p] = catalogWitness{Count: *decoded.CatalogFieldCount, Digest: decoded.CatalogFieldDigest}
		newIssues = append(newIssues, decoded.Issues...)
	}
	priorIssues := make([]ValidationIssue, 0)
	for _, p := range verifiedPaths {
		entry, ok := checkpoint.Pending[p]
		if !ok || strings.TrimSpace(entry.PriorAssessmentJSON) == "" {
			continue
		}
		prior, err := AssessmentFromJSON(entry.PriorAssessmentJSON)
		if err != nil || prior == nil {
			return false, nil
		}
		priorIssues = append(priorIssues, prior.Issues...)
	}
	var baseIssues []ValidationIssue
	if strings.TrimSpace(checkpoint.SchemaState.ErrorJSON) != "" {
		if err := json.Unmarshal([]byte(checkpoint.SchemaState.ErrorJSON), &baseIssues); err != nil {
			return false, nil
		}
	}
	expectedIssues, ok := subtractValidationIssues(baseIssues, priorIssues)
	if !ok {
		return false, nil
	}
	expectedIssues = append(expectedIssues, newIssues...)
	var stateIssues []ValidationIssue
	if strings.TrimSpace(snapshot.SchemaState.ErrorJSON) != "" {
		if err := json.Unmarshal([]byte(snapshot.SchemaState.ErrorJSON), &stateIssues); err != nil {
			return false, nil
		}
	}
	if !equalValidationIssues(expectedIssues, stateIssues) {
		return false, nil
	}
	catalog := catalogNodeWitnesses(snapshot.Nodes)
	fields := catalogFieldWitnesses(snapshot.FieldValues)
	outputs := ontologyOutputWitnesses(snapshot.NoteTypes, snapshot.Edges, snapshot.LinkDependencies)
	for p := range outputs {
		if _, ok := metadata[p]; !ok {
			return false, nil
		}
	}
	if len(staleOntologyOutputPaths(snapshot.NoteStates, nodeRowsByID(snapshot.Nodes), snapshot.NoteTypes, snapshot.Edges, snapshot.LinkDependencies, schemaHash)) > 0 {
		return false, nil
	}
	nodesByPath := make(map[string][]readmodel.NodeRow, len(projectablePaths))
	nodeByID := make(map[string]readmodel.NodeRow, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		if node.SchemaHash != schemaHash {
			return false, nil
		}
		if _, ok := metadata[node.NotePath]; !ok {
			return false, nil
		}
		nodesByPath[node.NotePath] = append(nodesByPath[node.NotePath], node)
		nodeByID[node.NodeID] = node
	}
	fieldRowsByNode := map[string]map[string]struct{}{}
	for _, field := range snapshot.FieldValues {
		node, ok := nodeByID[field.NodeID]
		if !ok || field.NotePath != node.NotePath || field.SchemaHash != schemaHash || field.UpdatedAt < node.UpdatedAt {
			return false, nil
		}
		if fieldRowsByNode[field.NodeID] == nil {
			fieldRowsByNode[field.NodeID] = map[string]struct{}{}
		}
		fieldRowsByNode[field.NodeID][strings.ToLower(strings.TrimSpace(field.FieldName))] = struct{}{}
	}
	for _, p := range projectablePaths {
		state, ok := snapshot.NoteStates[p]
		if !ok || state.SchemaHash != schemaHash || state.InputFingerprint == "" || state.ResolvedType != decodedAssessments[p].ResolvedType || snapshot.Assessments[p].UpdatedAt < state.UpdatedAt || catalogWitnessForPath(catalog, p) != expectedCatalog[p] || catalogWitnessForPath(fields, p) != expectedFields[p] || catalogWitnessForPath(outputs, p) != expectedOutputs[p] {
			return false, nil
		}
		for _, node := range nodesByPath[p] {
			if node.UpdatedAt < state.UpdatedAt || !ontologyNodeRequiredFieldRowsMaterialized(schema, node, fieldRowsByNode[node.NodeID], decodedAssessments[p]) {
				return false, nil
			}
		}
	}
	return true, nil
}
