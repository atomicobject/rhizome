package noderead

import (
	"context"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func (s *Scope) recordsForPaths(ctx context.Context, pathsList []string, profile HydrateProfile) ([]NodeRecord, error) {
	return s.recordsForPathsWithFields(ctx, pathsList, profile, nil)
}

func (s *Scope) recordsForPathsWithFields(ctx context.Context, pathsList []string, profile HydrateProfile, fields *NoteHydrateFields) ([]NodeRecord, error) {
	pathsList = normalizeStrings(pathsList)
	if len(pathsList) == 0 {
		return []NodeRecord{}, nil
	}
	mask := resolveNoteHydrateMask(fields)
	missing := make([]string, 0, len(pathsList))
	seenMissing := make(map[string]struct{}, len(pathsList))
	for _, path := range pathsList {
		if s.noteRecordSatisfiesMask(path, mask) {
			s.diagnostics.RecordHits++
			continue
		}
		if _, dup := seenMissing[path]; dup {
			continue
		}
		seenMissing[path] = struct{}{}
		missing = append(missing, path)
	}
	if len(missing) > 0 {
		if err := s.hydrateMissingNotesLocked(ctx, missing, mask); err != nil {
			return nil, err
		}
		s.diagnostics.RecordLoads++
	}
	var snapshotBeforeContent map[string]NodeRecord
	if profileNeedsContent(profile) {
		snapshotBeforeContent = make(map[string]NodeRecord, len(pathsList))
		for _, path := range pathsList {
			if rec, ok := s.recordByPath[path]; ok {
				snapshotBeforeContent[path] = rec
			}
		}
		loadedContent, generationChanged, err := s.ensureContentForPaths(ctx, pathsList)
		if err != nil {
			return nil, err
		}
		if generationChanged {
			out := make([]NodeRecord, 0, len(pathsList))
			for _, path := range pathsList {
				rec, ok := snapshotBeforeContent[path]
				if !ok {
					continue
				}
				rec = cloneNodeRecord(rec)
				if content, ok := loadedContent[path]; ok {
					rec.Content = content
				}
				out = append(out, rec)
			}
			return out, nil
		}
	}
	out := make([]NodeRecord, 0, len(pathsList))
	for _, path := range pathsList {
		if record, ok := s.recordByPath[path]; ok {
			out = append(out, cloneNodeRecord(record))
		}
	}
	return out, nil
}

func (s *Scope) hydrateMissingNotesLocked(ctx context.Context, missing []string, mask noteHydrateMask) error {
	if s.service.Store != nil {
		if err := s.hydrateStoreNotesLocked(ctx, missing, mask); err != nil {
			if canceled := readCancellation(ctx, err); canceled != nil {
				return canceled
			}
			return err
		}
	} else {
		for _, path := range missing {
			s.recordKnown[path] = true
		}
	}

	if s.hasOverlay() {
		overlayRecords, err := s.overlayNoteRecordsLocked(ctx, missing)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return canceled
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		byPath := make(map[string]NodeRecord, len(overlayRecords))
		for _, record := range overlayRecords {
			byPath[record.Path] = record
		}
		touched := s.overlayTouchedPathSetLocked(ctx)
		for _, path := range missing {
			if _, isTouched := touched[path]; !isTouched && !s.overlayHasPath(path) {
				continue
			}
			s.recordKnown[path] = true
			if record, ok := byPath[path]; ok {
				s.recordByPath[path] = record
				s.noteStateByPath[path] = fullNoteHydrateState()
			} else {
				delete(s.recordByPath, path)
				delete(s.noteStateByPath, path)
			}
		}
	}
	return ctx.Err()
}

func (s *Scope) hydrateStoreNotesLocked(ctx context.Context, pathsList []string, mask noteHydrateMask) error {
	needMetaPaths := make([]string, 0, len(pathsList))
	for _, path := range pathsList {
		st := s.noteStateByPath[path]
		if mask.needMetadata && (st == nil || !st.metadataLoaded) {
			needMetaPaths = append(needMetaPaths, path)
			continue
		}
		if !s.recordKnown[path] && !s.noteRowKnown[path] {
			seededTyped := s.service.ExactNoteMetadataRows == nil && s.typeRowsKnown[path] && strings.TrimSpace(s.typeRowsByPath[path].TypeName) != ""
			if !seededTyped {
				needMetaPaths = append(needMetaPaths, path)
			}
		}
	}
	if len(needMetaPaths) > 0 {
		if err := s.loadPathMetadataLocked(ctx, needMetaPaths); err != nil {
			return err
		}
	}

	recordsByPath := make(map[string]NodeRecord, len(pathsList))
	statesByPath := make(map[string]*noteHydrateState, len(pathsList))
	knownPaths := make([]string, 0, len(pathsList))
	notFoundPaths := make([]string, 0)

	for _, path := range pathsList {
		existing, hasExisting := s.recordByPath[path]
		row, hasRow := s.noteRowByPath[path]
		seededType := ""
		if s.typeRowsKnown[path] {
			seededType = strings.TrimSpace(s.typeRowsByPath[path].TypeName)
		}
		var rec NodeRecord
		var st *noteHydrateState
		switch {
		case hasExisting:
			rec = cloneNodeRecord(existing)
			st = s.noteStateByPath[path].clone()
		case hasRow:
			rec = NodeRecord{
				Ref:         ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindNote},
				Path:        path,
				Frontmatter: map[string]any{},
				InlineProps: map[string][]string{},
				Tags:        []string{},
			}
			st = &noteHydrateState{}
		case !mask.needMetadata && s.service.ExactNoteMetadataRows == nil && seededType != "":
			rec = NodeRecord{
				Ref:         ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindNote, TypeName: seededType},
				Path:        path,
				TypeName:    seededType,
				Frontmatter: map[string]any{},
				InlineProps: map[string][]string{},
				Tags:        []string{},
			}
			st = &noteHydrateState{typesLoaded: true}
		default:
			notFoundPaths = append(notFoundPaths, path)
			continue
		}

		if mask.needMetadata && !st.metadataLoaded && hasRow {
			if !st.titleRoleLoaded || rec.Title == "" {
				rec.Title = firstNonEmptyString(row.Title, noteTitle(path, nil))
			}
			rec.UpdatedAt = row.Mtime
			rec.Format = noteformat.FormatID(row.FormatID)
			rec.SourceRepresentation = ontology.SourceRepresentationUTF8
			rec.EvidenceRepresentation = ontology.EvidenceRepresentationProviderProjection
			rec.Capabilities = s.sourceCapabilities(row)
			st.metadataLoaded = true
		}

		recordsByPath[path] = rec
		statesByPath[path] = st
		knownPaths = append(knownPaths, path)
	}

	if len(knownPaths) == 0 {
		for _, path := range notFoundPaths {
			s.recordKnown[path] = true
		}
		return nil
	}

	// Types
	if mask.needTypes {
		needTypePaths := make([]string, 0, len(knownPaths))
		for _, path := range knownPaths {
			if !statesByPath[path].typesLoaded {
				needTypePaths = append(needTypePaths, path)
			}
		}
		if len(needTypePaths) > 0 {
			typeRows, err := s.typesByPathsLocked(ctx, needTypePaths)
			if err != nil {
				return err
			}
			for _, path := range needTypePaths {
				rec := recordsByPath[path]
				if t := strings.TrimSpace(typeRows[path].TypeName); t != "" {
					rec.TypeName = t
					rec.Ref.TypeName = t
				}
				recordsByPath[path] = rec
				statesByPath[path].typesLoaded = true
			}
		}
	}

	// Properties
	loadProperties := s.service.Store.CurrentNotePropertyValues
	if s.service.ExactNotePropertyValues != nil {
		loadProperties = s.service.ExactNotePropertyValues
	}
	if mask.allProperties {
		allPropsPaths := make([]string, 0, len(knownPaths))
		for _, path := range knownPaths {
			if !statesByPath[path].allPropsLoaded {
				allPropsPaths = append(allPropsPaths, path)
			}
		}
		if len(allPropsPaths) > 0 {
			propRows, err := loadProperties(ctx, allPropsPaths, nil, 0)
			if err != nil {
				return err
			}
			for _, path := range allPropsPaths {
				rec := recordsByPath[path]
				rec.Frontmatter = map[string]any{}
				rec.InlineProps = map[string][]string{}
				recordsByPath[path] = rec
				st := statesByPath[path]
				st.allPropsLoaded = true
				st.propsLoaded = nil
				// If section summaries were previously cached into InlineProps, clear
				// their catalog-loaded flag so Step F restores them cleanly.
				if st.allCatalogLoaded || len(st.catalogLoaded) > 0 {
					st.allCatalogLoaded = false
					st.catalogLoaded = nil
				}
			}
			applyNotePropertyRows(recordsByPath, propRows, nil)
		}
	} else if len(mask.onlyProps) > 0 {
		propPaths := make([]string, 0, len(knownPaths))
		wantedByPath := make(map[string]map[string]bool)
		unionMissing := make(map[string]struct{}, len(mask.onlyProps))
		for _, path := range knownPaths {
			st := statesByPath[path]
			if st.allPropsLoaded {
				continue
			}
			var missingForPath map[string]bool
			for _, prop := range mask.onlyProps {
				if st.propsLoaded[prop] {
					continue
				}
				if missingForPath == nil {
					missingForPath = make(map[string]bool, len(mask.onlyProps))
				}
				missingForPath[prop] = true
				unionMissing[prop] = struct{}{}
			}
			if len(missingForPath) > 0 {
				propPaths = append(propPaths, path)
				wantedByPath[path] = missingForPath
			}
		}
		if len(propPaths) > 0 && len(unionMissing) > 0 {
			queryProps := make([]string, 0, len(unionMissing))
			for prop := range unionMissing {
				queryProps = append(queryProps, prop)
			}
			sort.Strings(queryProps)
			propRows, err := loadProperties(ctx, propPaths, queryProps, 0)
			if err != nil {
				return err
			}
			applyNotePropertyRows(recordsByPath, propRows, wantedByPath)
			for _, path := range propPaths {
				st := statesByPath[path]
				if st.propsLoaded == nil {
					st.propsLoaded = make(map[string]bool, len(wantedByPath[path]))
				}
				for prop := range wantedByPath[path] {
					st.propsLoaded[prop] = true
				}
			}
		}
	}

	// Preserve fallback type detection from frontmatter when ontology_note_types had no row.
	typeFieldKey := ontoschema.TypeFieldName()
	for _, path := range knownPaths {
		rec := recordsByPath[path]
		if rec.TypeName == "" {
			if t := stringValue(rec.Frontmatter[typeFieldKey]); t != "" {
				rec.TypeName = t
				rec.Ref.TypeName = t
				recordsByPath[path] = rec
			}
		}
	}

	// Tags
	if mask.needTags {
		needTagPaths := make([]string, 0, len(knownPaths))
		for _, path := range knownPaths {
			if !statesByPath[path].tagsLoaded {
				needTagPaths = append(needTagPaths, path)
			}
		}
		if len(needTagPaths) > 0 {
			loadTags := s.service.Store.CurrentNoteTags
			if s.service.ExactNoteTags != nil {
				loadTags = s.service.ExactNoteTags
			}
			tagRows, err := loadTags(ctx, needTagPaths)
			if err != nil {
				return err
			}
			for _, path := range needTagPaths {
				rec := recordsByPath[path]
				rec.Tags = []string{}
				recordsByPath[path] = rec
				statesByPath[path].tagsLoaded = true
			}
			for _, row := range tagRows {
				rec, ok := recordsByPath[row.NotePath]
				if !ok {
					continue
				}
				rec.Tags = append(rec.Tags, row.TagNorm)
				recordsByPath[row.NotePath] = rec
			}
		}
	}

	// Issues
	if mask.needIssues {
		needIssuePaths := make([]string, 0, len(knownPaths))
		for _, path := range knownPaths {
			if !statesByPath[path].issuesLoaded {
				needIssuePaths = append(needIssuePaths, path)
			}
		}
		if len(needIssuePaths) > 0 {
			if err := s.ensureIssueFlagsLocked(ctx, needIssuePaths); err != nil {
				return err
			}
			for _, path := range needIssuePaths {
				rec := recordsByPath[path]
				rec.HasIssues = s.issueByPath[path]
				recordsByPath[path] = rec
				statesByPath[path].issuesLoaded = true
			}
		}
	}

	// Catalog fields and @display(role: TITLE)
	orderedRecords := make([]NodeRecord, len(knownPaths))
	orderedStates := make([]*noteHydrateState, len(knownPaths))
	for i, path := range knownPaths {
		orderedRecords[i] = recordsByPath[path]
		orderedStates[i] = statesByPath[path]
	}
	if mask.allCatalog || mask.needTitleRole || len(mask.catalogFields) > 0 {
		if err := s.hydrateCatalogFieldsForMask(ctx, orderedRecords, orderedStates, mask); err != nil {
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	for i, path := range knownPaths {
		s.recordByPath[path] = orderedRecords[i]
		s.noteStateByPath[path] = orderedStates[i]
		s.recordKnown[path] = true
	}
	for _, path := range notFoundPaths {
		s.recordKnown[path] = true
	}
	return nil
}

func applyNotePropertyRows(recordsByPath map[string]NodeRecord, propRows []semdb.NotePropertyValueRow, wantedByPath map[string]map[string]bool) {
	frontmatterLists := make(map[string]map[string][]semdb.NotePropertyValueRow)
	for _, row := range propRows {
		record, ok := recordsByPath[row.NotePath]
		if !ok {
			continue
		}
		if wantedByPath != nil {
			wanted := wantedByPath[row.NotePath]
			if !wanted[strings.ToLower(strings.TrimSpace(row.PropertyName))] {
				continue
			}
		}
		switch row.Source {
		case semdb.NotePropertySourceInline:
			record.InlineProps[row.PropertyName] = append(record.InlineProps[row.PropertyName], row.ValueText)
		default:
			if row.IsList {
				if frontmatterLists[row.NotePath] == nil {
					frontmatterLists[row.NotePath] = make(map[string][]semdb.NotePropertyValueRow)
				}
				frontmatterLists[row.NotePath][row.PropertyName] = append(frontmatterLists[row.NotePath][row.PropertyName], row)
				recordsByPath[row.NotePath] = record
				continue
			}
			record.Frontmatter[row.PropertyName] = propertyValue(row)
		}
		recordsByPath[row.NotePath] = record
	}
	for path, byName := range frontmatterLists {
		record, ok := recordsByPath[path]
		if !ok {
			continue
		}
		for name, rows := range byName {
			sort.Slice(rows, func(i, j int) bool { return rows[i].ListOrdinal < rows[j].ListOrdinal })
			values := make([]any, 0, len(rows))
			for _, row := range rows {
				if semdb.IsEmptyListSentinel(row) {
					continue
				}
				values = append(values, propertyValue(row))
			}
			record.Frontmatter[name] = values
		}
		recordsByPath[path] = record
	}
}
