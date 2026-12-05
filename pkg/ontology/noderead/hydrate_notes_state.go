package noderead

import (
	"sort"
	"strings"

	semdb "github.com/atomicobject/rhizome/pkg/store"
)

type noteHydrateState struct {
	metadataLoaded   bool
	allPropsLoaded   bool
	propsLoaded      map[string]bool
	tagsLoaded       bool
	typesLoaded      bool
	issuesLoaded     bool
	allCatalogLoaded bool
	catalogLoaded    map[string]bool
	titleRoleLoaded  bool
}

func fullNoteHydrateState() *noteHydrateState {
	return &noteHydrateState{
		metadataLoaded:   true,
		allPropsLoaded:   true,
		tagsLoaded:       true,
		typesLoaded:      true,
		issuesLoaded:     true,
		allCatalogLoaded: true,
		titleRoleLoaded:  true,
	}
}

func (st *noteHydrateState) clone() *noteHydrateState {
	if st == nil {
		return &noteHydrateState{}
	}
	cp := *st
	if len(st.propsLoaded) > 0 {
		cp.propsLoaded = make(map[string]bool, len(st.propsLoaded))
		for k, v := range st.propsLoaded {
			cp.propsLoaded[k] = v
		}
	}
	if len(st.catalogLoaded) > 0 {
		cp.catalogLoaded = make(map[string]bool, len(st.catalogLoaded))
		for k, v := range st.catalogLoaded {
			cp.catalogLoaded[k] = v
		}
	}
	return &cp
}

type noteHydrateMask struct {
	needMetadata  bool
	allProperties bool
	onlyProps     []string
	needTags      bool
	needTypes     bool
	needIssues    bool
	allCatalog    bool
	catalogFields []string
	needTitleRole bool
}

func resolveNoteHydrateMask(fields *NoteHydrateFields) noteHydrateMask {
	if fields == nil {
		return noteHydrateMask{
			needMetadata:  true,
			allProperties: true,
			needTags:      true,
			needTypes:     true,
			needIssues:    true,
			allCatalog:    true,
			needTitleRole: true,
		}
	}
	mask := noteHydrateMask{
		needMetadata:  fields.NeedMetadata,
		allProperties: fields.AllProperties,
		needTags:      fields.NeedTags,
		needTypes:     fields.NeedTypes,
		needIssues:    fields.NeedIssues,
		catalogFields: normalizeLowerUnique(fields.CatalogFields),
		needTitleRole: fields.NeedTitleRole,
	}
	if !mask.allProperties {
		mask.onlyProps = normalizeLowerUnique(fields.OnlyProperties)
	}
	if mask.needTitleRole || len(mask.catalogFields) > 0 {
		mask.needTypes = true
	}
	return mask
}

func (st *noteHydrateState) satisfies(mask noteHydrateMask) bool {
	if st == nil {
		return false
	}
	if mask.needMetadata && !st.metadataLoaded {
		return false
	}
	if mask.allProperties {
		if !st.allPropsLoaded {
			return false
		}
	} else if !st.allPropsLoaded {
		for _, prop := range mask.onlyProps {
			if !st.propsLoaded[prop] {
				return false
			}
		}
	}
	if mask.needTags && !st.tagsLoaded {
		return false
	}
	if mask.needTypes && !st.typesLoaded {
		return false
	}
	if mask.needIssues && !st.issuesLoaded {
		return false
	}
	if mask.allCatalog {
		if !st.allCatalogLoaded {
			return false
		}
	} else if !st.allCatalogLoaded {
		for _, field := range mask.catalogFields {
			if !st.catalogLoaded[field] {
				return false
			}
		}
	}
	if mask.needTitleRole && !st.titleRoleLoaded {
		return false
	}
	return true
}

func (s *Scope) noteRecordSatisfiesMask(path string, mask noteHydrateMask) bool {
	if !s.recordKnown[path] {
		return false
	}
	if _, exists := s.recordByPath[path]; !exists {
		// Known non-existent or overlay-deleted note needs no further hydration.
		return true
	}
	return s.noteStateByPath[path].satisfies(mask)
}

func normalizeLowerUnique(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		norm := strings.ToLower(strings.TrimSpace(value))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	sort.Strings(out)
	return out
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
