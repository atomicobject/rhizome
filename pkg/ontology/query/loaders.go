package query

import (
	"context"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

type loadersHydrateState struct {
	metadataLoaded  bool
	allPropsLoaded  bool
	propsLoaded     map[string]bool
	tagsLoaded      bool
	typesLoaded     bool
	issuesLoaded    bool
	allCatalog      bool
	catalogLoaded   map[string]bool
	titleRoleLoaded bool
}

func (st *loadersHydrateState) satisfies(fields *noderead.NoteHydrateFields) bool {
	if st == nil {
		return false
	}
	if fields == nil {
		return st.metadataLoaded && st.allPropsLoaded && st.tagsLoaded && st.typesLoaded && st.issuesLoaded && st.allCatalog && st.titleRoleLoaded
	}
	if fields.NeedMetadata && !st.metadataLoaded {
		return false
	}
	if fields.AllProperties {
		if !st.allPropsLoaded {
			return false
		}
	} else if !st.allPropsLoaded {
		for _, prop := range fields.OnlyProperties {
			if !st.propsLoaded[strings.ToLower(strings.TrimSpace(prop))] {
				return false
			}
		}
	}
	if fields.NeedTags && !st.tagsLoaded {
		return false
	}
	if (fields.NeedTypes || fields.NeedTitleRole || len(fields.CatalogFields) > 0) && !st.typesLoaded {
		return false
	}
	if fields.NeedIssues && !st.issuesLoaded {
		return false
	}
	if !st.allCatalog {
		for _, field := range fields.CatalogFields {
			if !st.catalogLoaded[strings.ToLower(strings.TrimSpace(field))] {
				return false
			}
		}
	}
	if fields.NeedTitleRole && !st.titleRoleLoaded {
		return false
	}
	return true
}

func (st *loadersHydrateState) mark(fields *noderead.NoteHydrateFields) {
	if fields == nil {
		st.metadataLoaded = true
		st.allPropsLoaded = true
		st.propsLoaded = nil
		st.tagsLoaded = true
		st.typesLoaded = true
		st.issuesLoaded = true
		st.allCatalog = true
		st.catalogLoaded = nil
		st.titleRoleLoaded = true
		return
	}
	if fields.NeedMetadata {
		st.metadataLoaded = true
	}
	if fields.AllProperties {
		st.allPropsLoaded = true
		st.propsLoaded = nil
	} else if !st.allPropsLoaded && len(fields.OnlyProperties) > 0 {
		if st.propsLoaded == nil {
			st.propsLoaded = make(map[string]bool, len(fields.OnlyProperties))
		}
		for _, prop := range fields.OnlyProperties {
			if norm := strings.ToLower(strings.TrimSpace(prop)); norm != "" {
				st.propsLoaded[norm] = true
			}
		}
	}
	if fields.NeedTags {
		st.tagsLoaded = true
	}
	if fields.NeedTypes || fields.NeedTitleRole || len(fields.CatalogFields) > 0 {
		st.typesLoaded = true
	}
	if fields.NeedIssues {
		st.issuesLoaded = true
	}
	if !st.allCatalog && len(fields.CatalogFields) > 0 {
		if st.catalogLoaded == nil {
			st.catalogLoaded = make(map[string]bool, len(fields.CatalogFields))
		}
		for _, field := range fields.CatalogFields {
			if norm := strings.ToLower(strings.TrimSpace(field)); norm != "" {
				st.catalogLoaded[norm] = true
			}
		}
	}
	if fields.NeedTitleRole {
		st.titleRoleLoaded = true
	}
}

type loaders struct {
	deps         Deps
	vaultPaths   paths.VaultPaths
	scope        *noderead.Scope
	recordByPath map[string]*noteRecord
	recordKnown  map[string]bool
	recordState  map[string]*loadersHydrateState
	typeByPath   map[string]semdb.OntologyNoteTypeRow
	typeKnown    map[string]bool
}

func newLoaders(deps Deps, schema *ontoschema.Schema) (*loaders, error) {
	return newLoadersWithSharedPaths(deps, schema, nil)
}

func newLoadersWithVaultPaths(deps Deps, schema *ontoschema.Schema, vaultPaths paths.VaultPaths, sharedPaths *noderead.SharedNotePathCache) *loaders {
	return &loaders{
		deps:       deps,
		vaultPaths: vaultPaths,
		// One Scope per Execute call (or per concurrent root worker) keeps
		// relation/type/hydration caches shared across field selections without
		// leaking request-shaped data into the process.
		scope: func() *noderead.Scope {
			service := noderead.NewService(deps.VaultDef, deps.NoteReader, deps.Store, schema).WithNoteFormats(deps.NoteFormats)
			service.ExactNoteMetadataRows = deps.ExactNoteMetadataRows
			service.ExactNotePropertyValues = deps.ExactNotePropertyValues
			service.ExactNoteTags = deps.ExactNoteTags
			return service.NewScope(noderead.ScopeOptions{ReadOverlay: deps.ReadOverlay, SharedNotePathCache: sharedPaths})
		}(),
		recordByPath: make(map[string]*noteRecord),
		recordKnown:  make(map[string]bool),
		recordState:  make(map[string]*loadersHydrateState),
		typeByPath:   make(map[string]semdb.OntologyNoteTypeRow),
		typeKnown:    make(map[string]bool),
	}
}

func (l *loaders) seedNoteTypes(types map[string]semdb.OntologyNoteTypeRow) {
	if l == nil || len(types) == 0 {
		return
	}
	var fresh map[string]semdb.OntologyNoteTypeRow
	for path, row := range types {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		if _, exists := l.typeByPath[path]; !exists {
			l.typeByPath[path] = row
			l.typeKnown[path] = true
			if fresh == nil {
				fresh = make(map[string]semdb.OntologyNoteTypeRow, len(types))
			}
			fresh[path] = row
		}
	}
	if len(fresh) > 0 {
		l.scope.SeedNoteTypes(fresh)
	}
}

func (l *loaders) noteRowsByType(ctx context.Context, typeName string, limit int) ([]*noteRecord, error) {
	pathsList, err := l.deps.Store.OntologyPathsByType(ctx, typeName, limit)
	if err != nil {
		return nil, err
	}
	return l.recordsForPaths(ctx, pathsList)
}

func (l *loaders) recordsForPaths(ctx context.Context, pathsList []string) ([]*noteRecord, error) {
	return l.recordsForPathsWithFields(ctx, pathsList, nil)
}

func (l *loaders) recordsForPathsWithFields(ctx context.Context, pathsList []string, fields *noderead.NoteHydrateFields) ([]*noteRecord, error) {
	pathsList = normalizeStrings(pathsList)
	if len(pathsList) == 0 {
		return []*noteRecord{}, nil
	}
	missing := make([]string, 0, len(pathsList))
	seen := make(map[string]struct{}, len(pathsList))
	for _, notePath := range pathsList {
		if l.recordKnown[notePath] {
			if l.recordByPath[notePath] == nil || l.recordState[notePath].satisfies(fields) {
				continue
			}
		}
		if _, dup := seen[notePath]; dup {
			continue
		}
		seen[notePath] = struct{}{}
		missing = append(missing, notePath)
	}

	if len(missing) > 0 {
		scopeRecords, err := l.scope.Hydrate(ctx, noteRefsForPaths(missing), noderead.HydrateOptions{
			Profile:    noderead.HydrateSummary,
			NoteFields: fields,
		})
		if err != nil {
			return nil, err
		}
		loaded := noteRecordsFromNodeRecords(scopeRecords)
		loadedByPath := make(map[string]*noteRecord, len(loaded))
		for _, record := range loaded {
			if record != nil {
				loadedByPath[record.Path] = record
			}
		}
		for _, notePath := range missing {
			l.recordKnown[notePath] = true
			if record := loadedByPath[notePath]; record != nil {
				if existing := l.recordByPath[notePath]; existing != nil {
					mergeNoteRecord(existing, record)
				} else {
					l.recordByPath[notePath] = record
				}
				st := l.recordState[notePath]
				if st == nil {
					st = &loadersHydrateState{}
					l.recordState[notePath] = st
				}
				st.mark(fields)
			}
		}
	}
	out := make([]*noteRecord, 0, len(pathsList))
	for _, notePath := range pathsList {
		if record := l.recordByPath[notePath]; record != nil {
			out = append(out, record)
		}
	}
	return out, nil
}

func mergeNoteRecord(dst, src *noteRecord) {
	if dst == nil || src == nil {
		return
	}
	if src.Content != "" {
		dst.Content = src.Content
	}
	if len(src.InlineProps) > 0 {
		dst.InlineProps = cloneInlineProps(src.InlineProps)
	}
	if len(src.Frontmatter) > 0 {
		dst.Frontmatter = cloneMap(src.Frontmatter)
		dst.NumberText = src.NumberText
	}
	if len(src.IndexedFields) > 0 {
		dst.IndexedFields = src.IndexedFields
	}
	if len(src.Tags) > 0 {
		dst.Tags = cloneStrings(src.Tags)
	}
	if src.Title != "" {
		dst.Title = src.Title
	}
	if src.TypeName != "" {
		dst.TypeName = src.TypeName
	}
	if src.Format != "" {
		dst.Format = src.Format
	}
	if src.SourceRepresentation != "" {
		dst.SourceRepresentation = src.SourceRepresentation
	}
	if src.EvidenceRepresentation != "" {
		dst.EvidenceRepresentation = src.EvidenceRepresentation
	}
	if len(src.Capabilities) > 0 {
		dst.Capabilities = append([]noteformat.Capability(nil), src.Capabilities...)
	}
}

func (l *loaders) hydrateContentForPath(ctx context.Context, notePath string) (*noteRecord, error) {
	notePath = strings.TrimSpace(notePath)
	if notePath == "" {
		return nil, nil
	}
	scopeRecords, err := l.scope.Hydrate(ctx, []ontology.NodeRef{{NotePath: notePath, Kind: ontology.NodeKindNote}}, noderead.HydrateOptions{
		Profile:    noderead.HydrateContent,
		NoteFields: &noderead.NoteHydrateFields{},
	})
	if err != nil || len(scopeRecords) == 0 {
		return nil, err
	}
	record := noteRecordsFromNodeRecords(scopeRecords)[0]
	if existing := l.recordByPath[notePath]; existing != nil {
		mergeNoteRecord(existing, record)
		record = existing
	} else {
		l.recordByPath[notePath] = record
	}
	l.recordKnown[notePath] = true
	return record, nil
}

func (l *loaders) rememberNodeViews(views []noderead.NodeView) {
	if len(views) == 0 {
		return
	}
	records := noteRecordsFromNodeRecords(views)
	for _, record := range records {
		if record == nil || record.Path == "" {
			continue
		}
		l.recordKnown[record.Path] = true
		if existing := l.recordByPath[record.Path]; existing != nil {
			mergeNoteRecord(existing, record)
			continue
		}
		l.recordByPath[record.Path] = record
	}
}

func (l *loaders) refreshRecords(records []*noteRecord) []*noteRecord {
	if len(records) == 0 {
		return records
	}
	out := make([]*noteRecord, 0, len(records))
	for _, record := range records {
		if record == nil || record.Path == "" {
			out = append(out, record)
			continue
		}
		cached := l.recordByPath[record.Path]
		if cached == nil || cached == record {
			out = append(out, record)
			continue
		}
		score := record.Score
		refreshed := *cached
		refreshed.Score = score
		out = append(out, &refreshed)
	}
	return out
}

func (l *loaders) ontologyTypesByPaths(ctx context.Context, pathsList []string) (map[string]semdb.OntologyNoteTypeRow, error) {
	pathsList = normalizeStrings(pathsList)
	if len(pathsList) == 0 {
		return map[string]semdb.OntologyNoteTypeRow{}, nil
	}
	missing := make([]string, 0, len(pathsList))
	out := make(map[string]semdb.OntologyNoteTypeRow, len(pathsList))
	for _, notePath := range pathsList {
		if row, ok := l.typeByPath[notePath]; ok {
			out[notePath] = row
			continue
		}
		if l.typeKnown[notePath] {
			continue
		}
		missing = append(missing, notePath)
	}

	if len(missing) > 0 {
		rows, err := l.scope.TypesByPaths(ctx, missing)
		if err != nil {
			return nil, err
		}
		for _, notePath := range missing {
			l.typeKnown[notePath] = true
		}
		for notePath, row := range rows {
			l.typeByPath[notePath] = row
			out[notePath] = row
		}
	}
	return out, nil
}

func (l *loaders) assessmentsByPaths(ctx context.Context, pathsList []string) (map[string]*ontology.NoteAssessment, error) {
	return l.scope.AssessmentsByPaths(ctx, pathsList)
}

func (l *loaders) issueAssessmentsByPaths(ctx context.Context, pathsList []string) (map[string]*ontology.NoteAssessment, error) {
	return l.scope.IssueAssessmentsByPaths(ctx, pathsList)
}

func (l *loaders) structuralEdges(ctx context.Context, sources []string, relation string) (map[string][]semdb.OntologyEdgeRow, error) {
	result, err := l.scope.Edges(ctx, noderead.NeighborhoodRequest{
		Sources: noteRefsForPaths(sources), Direction: noderead.TraversalDirectionOutbound,
		RelationNames: optionalSingle(relation), IncludeStructural: true,
	})
	return edgeRowsBySource(result), err
}

func (l *loaders) ambientEdges(ctx context.Context, sources []string, relation string, provenance map[string]struct{}, dstType string, limitPerSource int) (map[string][]semdb.OntologyEdgeRow, error) {
	result, err := l.scope.Edges(ctx, noderead.NeighborhoodRequest{
		Sources: noteRefsForPaths(sources), Direction: noderead.TraversalDirectionOutbound,
		RelationNames: optionalSingle(relation), IncludeAmbient: true, Provenance: provenance,
		TargetTypes: optionalSingle(dstType), FirstPerSource: limitPerSource,
	})
	return edgeRowsBySource(result), err
}

func edgeRowsBySource(result noderead.NeighborhoodResult) map[string][]semdb.OntologyEdgeRow {
	rows := make(map[string][]semdb.OntologyEdgeRow, len(result.Sources))
	for _, source := range result.Sources {
		rows[source.Source.NotePath] = nil
		for _, edge := range source.Edges {
			row := edge.Edge
			if row.DstType == "" {
				row.DstType = edge.TargetType
			}
			rows[source.Source.NotePath] = append(rows[source.Source.NotePath], row)
		}
	}
	return rows
}

func noteRefsForPaths(pathsList []string) []ontology.NodeRef {
	out := make([]ontology.NodeRef, 0, len(pathsList))
	for _, notePath := range pathsList {
		if notePath = strings.TrimSpace(notePath); notePath != "" {
			out = append(out, ontology.NodeRef{NotePath: notePath, Kind: ontology.NodeKindNote})
		}
	}
	return out
}

func noteRecordsFromNodeRecords(records []noderead.NodeRecord) []*noteRecord {
	out := make([]*noteRecord, 0, len(records))
	for _, record := range records {
		out = append(out, &noteRecord{
			IndexedFields:          record.FieldValues,
			Path:                   record.Path,
			Title:                  record.Title,
			Content:                record.Content,
			Frontmatter:            cloneMap(record.Frontmatter),
			NumberText:             record.NumberText,
			InlineProps:            cloneInlineProps(record.InlineProps),
			Tags:                   cloneStrings(record.Tags),
			TypeName:               record.TypeName,
			Format:                 record.Format,
			SourceRepresentation:   record.SourceRepresentation,
			EvidenceRepresentation: record.EvidenceRepresentation,
			Capabilities:           append([]noteformat.Capability(nil), record.Capabilities...),
		})
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneInlineProps(in map[string][]string) map[string][]string {
	if len(in) == 0 {
		return map[string][]string{}
	}
	out := make(map[string][]string, len(in))
	for key, values := range in {
		out[key] = cloneStrings(values)
	}
	return out
}

func normalizeStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}

func stringValue(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}
