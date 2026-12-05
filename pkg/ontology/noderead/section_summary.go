package noderead

import (
	"context"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// hydrateCatalogFieldsForMask adds catalog-only fields (SourcePath and section
// summaries) and the @display(role: TITLE) value as the record title using the
// batched catalog seam without source reads, fetching only the requested fields
// that are not yet hydrated on each record.
func (s *Scope) hydrateCatalogFieldsForMask(ctx context.Context, records []NodeRecord, states []*noteHydrateState, mask noteHydrateMask) error {
	if s.service.Schema == nil || (!mask.allCatalog && !mask.needTitleRole && len(mask.catalogFields) == 0) {
		return nil
	}
	selected := make([]NodeRecord, 0, len(records))
	// per-path map of wanted catalog field name (lowercase) -> isSourcePath
	fieldsByPath := make(map[string]map[string]bool)
	needTitleByPath := make(map[string]string) // path -> lowercase title field name
	wantedUnion := make(map[string]struct{})

	wantedSet := make(map[string]struct{}, len(mask.catalogFields))
	for _, name := range mask.catalogFields {
		wantedSet[name] = struct{}{}
	}

	for i, record := range records {
		st := states[i]
		noteType := s.service.Schema.Types[record.TypeName]
		if noteType == nil {
			if mask.needTitleRole || mask.allCatalog {
				st.titleRoleLoaded = true
			}
			if mask.allCatalog {
				st.allCatalogLoaded = true
			} else if len(mask.catalogFields) > 0 {
				if st.catalogLoaded == nil {
					st.catalogLoaded = map[string]bool{}
				}
				for _, name := range mask.catalogFields {
					st.catalogLoaded[name] = true
				}
			}
			continue
		}

		names := map[string]bool{}
		if mask.allCatalog {
			if !st.allCatalogLoaded {
				for _, field := range noteType.Fields {
					if field.SourcePath != "" || ontoschema.IsSectionSummary(field) {
						lower := strings.ToLower(field.Name)
						if st.catalogLoaded != nil && st.catalogLoaded[lower] {
							continue
						}
						names[lower] = field.SourcePath != ""
						wantedUnion[lower] = struct{}{}
					}
				}
			}
		} else if len(wantedSet) > 0 {
			for _, field := range noteType.Fields {
				if field.SourcePath != "" || ontoschema.IsSectionSummary(field) {
					lower := strings.ToLower(field.Name)
					if _, wanted := wantedSet[lower]; !wanted {
						continue
					}
					if st.allCatalogLoaded || (st.catalogLoaded != nil && st.catalogLoaded[lower]) {
						continue
					}
					names[lower] = field.SourcePath != ""
					wantedUnion[lower] = struct{}{}
				}
			}
		}

		titleField := ontoschema.TitleField(noteType.Fields)
		wantTitle := (mask.needTitleRole || mask.allCatalog) && !st.titleRoleLoaded && titleField != nil
		if wantTitle {
			lowerTitle := strings.ToLower(titleField.Name)
			needTitleByPath[record.Path] = lowerTitle
			wantedUnion[lowerTitle] = struct{}{}
		}

		if len(names) > 0 || wantTitle {
			selected = append(selected, record)
			fieldsByPath[record.Path] = names
		} else {
			// Nothing to fetch from SQL for this record; mark requested bits loaded.
			if mask.needTitleRole || mask.allCatalog {
				st.titleRoleLoaded = true
			}
			if mask.allCatalog {
				st.allCatalogLoaded = true
			} else if len(mask.catalogFields) > 0 {
				if st.catalogLoaded == nil {
					st.catalogLoaded = map[string]bool{}
				}
				for _, name := range mask.catalogFields {
					st.catalogLoaded[name] = true
				}
			}
		}
	}
	if len(selected) == 0 || len(wantedUnion) == 0 {
		return nil
	}

	fieldNames := make([]string, 0, len(wantedUnion))
	for name := range wantedUnion {
		fieldNames = append(fieldNames, name)
	}
	sort.Strings(fieldNames)

	indexed, err := s.indexedRecordFieldValues(ctx, selected, fieldNames)
	if err != nil {
		return err
	}

	for i, record := range records {
		names, ok := fieldsByPath[record.Path]
		if !ok {
			continue
		}
		for name, isSourcePath := range names {
			if isSourcePath {
				if records[i].FieldValues != nil {
					delete(records[i].FieldValues, name)
				}
			} else {
				delete(records[i].InlineProps, name)
			}
		}
		titleFieldName := needTitleByPath[record.Path]
		for _, row := range indexed[RefIdentityKey(record.Ref)] {
			rowFieldLower := strings.ToLower(strings.TrimSpace(row.FieldName))
			if titleFieldName != "" && rowFieldLower == titleFieldName && strings.TrimSpace(row.ValueText) != "" {
				records[i].Title = strings.TrimSpace(row.ValueText)
			}
			nested, selectedField := names[rowFieldLower]
			if !selectedField {
				continue
			}
			if nested {
				if records[i].FieldValues == nil {
					records[i].FieldValues = map[string][]readmodel.FieldValueRow{}
				}
				records[i].FieldValues[rowFieldLower] = append(records[i].FieldValues[rowFieldLower], row)
			} else {
				records[i].InlineProps[rowFieldLower] = append(records[i].InlineProps[rowFieldLower], row.ValueText)
			}
		}
		st := states[i]
		if mask.needTitleRole || mask.allCatalog {
			st.titleRoleLoaded = true
		}
		if mask.allCatalog {
			st.allCatalogLoaded = true
			st.catalogLoaded = nil
		} else if len(mask.catalogFields) > 0 {
			if st.catalogLoaded == nil {
				st.catalogLoaded = map[string]bool{}
			}
			for _, name := range mask.catalogFields {
				st.catalogLoaded[name] = true
			}
		}
	}
	return nil
}
