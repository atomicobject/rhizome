package ontology

import (
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"
	"time"
)

func buildOntologyNodeCatalogReadModel(schema *ontoschema.Schema, results []noteSyncResult, linkResolver OntologyLinkTargetResolver) (readmodel.NodeReadModel, error) {
	if schema == nil || len(results) == 0 {
		return readmodel.NodeReadModel{}, nil
	}
	var paths []string
	var nodes []readmodel.NodeRow
	var fields []readmodel.FieldValueRow
	var dependencies []readmodel.LinkDependencyRow
	var searchTexts []readmodel.RecordSearchText
	now := time.Now().Unix()
	for _, result := range results {
		if strings.TrimSpace(result.path) != "" {
			paths = append(paths, result.path)
		}
		projected := result.projected
		if projected == nil {
			continue
		}
		readModel, err := buildIntelOntologyNodeReadModel(schema, projected.root, projected.resolver, now, BuildIntelOntologyNodeReadModelOptions{LinkResolver: linkResolver})
		if err != nil {
			return readmodel.NodeReadModel{}, err
		}
		paths = append(paths, readModel.NotePaths...)
		nodes = append(nodes, readModel.Nodes...)
		fields = append(fields, readModel.FieldValues...)
		dependencies = append(dependencies, readModel.LinkDependencies...)
		searchTexts = append(searchTexts, readModel.RecordSearchTexts...)
	}
	return readmodel.NodeReadModel{
		NotePaths:         normalizeStringSet(paths),
		Nodes:             nodes,
		FieldValues:       fields,
		LinkDependencies:  dependencies,
		RecordSearchTexts: searchTexts,
	}, nil
}

func ontologyTypeResolverFromSyncResults(results []noteSyncResult, external *externalOntologyTypes) func(string) string {
	resolved := make(map[string]string, len(results))
	for _, result := range results {
		typeName := ""
		if result.assessment != nil {
			typeName = strings.TrimSpace(result.assessment.ResolvedType)
		}
		if typeName == "" && result.noteType != nil {
			typeName = strings.TrimSpace(result.noteType.TypeName)
		}
		resolved[result.path] = typeName
	}
	return func(path string) string {
		if typeName, ok := resolved[path]; ok {
			return typeName
		}
		return external.resolve(path)
	}
}
