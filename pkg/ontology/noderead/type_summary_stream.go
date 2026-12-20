package noderead

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// summarizeTypesLocked counts and previews types from one indexed snapshot.
// It ranks in SQL unless scope reads may override indexed titles or flags,
// every type is small, or SQL keys disagree with list items; then it streams.
func (s *Scope) summarizeTypesLocked(ctx context.Context, accepted map[string][]string, limit int, results map[string]ontology.TypeListResult) (bool, error) {
	if len(s.flagKnown) == 0 && len(s.noteRowKnown) == 0 {
		usable, ranked, err := s.boundTypeSummariesLocked(ctx, accepted, limit, results)
		if err != nil || !usable || ranked {
			return usable, err
		}
	}
	return s.streamTypeSummariesLocked(ctx, accepted, limit, results)
}

// summaryOrder is the stream's encounter order. Its first row wins both
// identity dedupe and ties on the public sort keys.
func summaryOrder(a, b readmodel.SummaryRow) int {
	return cmp.Or(strings.Compare(a.Node.TypeName, b.Node.TypeName), strings.Compare(a.Node.NotePath, b.Node.NotePath),
		strings.Compare(a.Node.NodeKind, b.Node.NodeKind), strings.Compare(a.Node.NodeID, b.Node.NodeID))
}

func (s *Scope) boundTypeSummariesLocked(ctx context.Context, accepted map[string][]string, limit int, results map[string]ontology.TypeListResult) (usable, ranked bool, err error) {
	typesByName := make(map[string][]string, len(accepted))
	var all []string
	for name, types := range accepted {
		types = slices.Compact(slices.Sorted(slices.Values(types)))
		typesByName[name] = types
		all = append(all, types...)
	}
	read, usable, err := s.service.Store.OntologySummaryRead(ctx, all, ontology.OntologyMaterializationVersion, limit)
	if err != nil || !usable || read.Unranked {
		return usable, false, err
	}
	type entry struct {
		row           readmodel.SummaryRow
		item          ontology.NodeListItem
		ref, identity string
	}
	previews := make(map[string][]entry, len(read.Previews))
	for typeName, candidates := range read.Previews {
		for _, candidate := range candidates {
			item := s.summaryListItem(candidate.SummaryRow)
			if item.Title != candidate.SortTitle || item.Ref.String() != candidate.SortRef {
				return true, false, nil
			}
			previews[typeName] = append(previews[typeName], entry{row: candidate.SummaryRow, item: item, ref: candidate.SortRef})
		}
	}
	shared := make([]entry, 0, len(read.Shared))
	identityPath := map[string]string{}
	for _, row := range read.Shared {
		item := s.summaryListItem(row)
		identity := RefIdentityKey(item.Ref)
		// Issue hosts count raw paths, so a dropped duplicate must share its winner's.
		if path, ok := identityPath[identity]; ok && path != row.Node.NotePath {
			return true, false, nil
		}
		identityPath[identity] = row.Node.NotePath
		shared = append(shared, entry{row: row, item: item, ref: item.Ref.String(), identity: identity})
	}
	// Encounter order sorts by type first, so each type's run stays in order.
	slices.SortFunc(shared, func(a, b entry) int { return summaryOrder(a.row, b.row) })
	sharedByType := map[string][]entry{}
	for _, e := range shared {
		sharedByType[e.row.Node.TypeName] = append(sharedByType[e.row.Node.TypeName], e)
	}
	for name, types := range typesByName {
		result := results[name]
		hosts := map[string]bool{}
		var entries []entry
		seen := map[string]bool{}
		for _, typeName := range types {
			result.Count += read.TypeRows[typeName]
			for _, path := range read.IssueHosts[typeName] {
				hosts[path] = true
			}
			for _, e := range sharedByType[typeName] {
				if seen[e.identity] {
					result.Count--
					continue
				}
				seen[e.identity] = true
				entries = append(entries, e)
			}
		}
		result.IssueCount = len(hosts)
		if limit > 0 {
			for _, typeName := range types {
				entries = append(entries, previews[typeName]...)
			}
			// sortNodeListItems over encounter order, as the stream keeps its
			// first row on ties; encounter keys are unique, so one sort suffices.
			slices.SortFunc(entries, func(a, b entry) int {
				return cmp.Or(strings.Compare(a.item.Title, b.item.Title), strings.Compare(a.ref, b.ref), summaryOrder(a.row, b.row))
			})
			for _, e := range entries[:min(limit, len(entries))] {
				result.Items = append(result.Items, e.item)
			}
		}
		results[name] = result
	}
	return true, true, nil
}

// summaryListItem renders a summary row as its type listing item, preferring
// issue flags and note metadata this scope already loaded.
func (s *Scope) summaryListItem(row readmodel.SummaryRow) ontology.NodeListItem {
	n := row.Node
	issue := row.HasIssues
	if s.flagKnown[n.NotePath] {
		issue = s.issueByPath[n.NotePath]
	}
	if n.NodeKind == string(ontology.NodeKindNote) {
		title, mtime := row.MetadataTitle, row.MetadataMtime
		if s.noteRowKnown[n.NotePath] {
			title, mtime = s.noteRowByPath[n.NotePath].Title, s.noteRowByPath[n.NotePath].Mtime
		}
		return ontology.NodeListItem{Ref: ontology.NodeRef{NotePath: n.NotePath, Kind: ontology.NodeKindNote}, Title: firstNonEmptyString(title, n.NotePath),
			ResolvedType: n.TypeName, NotePath: n.NotePath, UpdatedAt: mtime, HasIssues: issue}
	}
	return ontology.NodeListItem{Ref: nodeRefFromCatalogRow(n), Title: firstNonEmptyString(n.DisplayLabel, n.Title, n.SourceLocator, n.NotePath),
		ResolvedType: n.TypeName, NotePath: n.NotePath, UpdatedAt: n.UpdatedAt, HasIssues: issue}
}

func (s *Scope) streamTypeSummariesLocked(ctx context.Context, accepted map[string][]string, limit int, results map[string]ontology.TypeListResult) (bool, error) {
	byType := map[string][]string{}
	seen := map[string]map[string]bool{}
	issueHosts := map[string]map[string]bool{}
	for name, types := range accepted {
		seen[name] = map[string]bool{}
		issueHosts[name] = map[string]bool{}
		for _, t := range types {
			byType[t] = append(byType[t], name)
		}
	}
	types := make([]string, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	return s.service.Store.VisitOntologySummaryRows(ctx, types, ontology.OntologyMaterializationVersion, func(row readmodel.SummaryRow) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := s.summaryListItem(row)
		issue := item.HasIssues
		key := RefIdentityKey(item.Ref)
		for _, name := range byType[row.Node.TypeName] {
			if seen[name][key] {
				continue
			}
			seen[name][key] = true
			result := results[name]
			result.Count++
			if issue && !issueHosts[name][item.NotePath] {
				result.IssueCount++
				issueHosts[name][item.NotePath] = true
			}
			if limit > 0 {
				// Keep the stable first winner when both public sort keys tie.
				result.Items = append(result.Items, item)
				sortNodeListItems(result.Items)
				if len(result.Items) > limit {
					result.Items = result.Items[:limit]
				}
			}
			results[name] = result
		}
		return nil
	})
}

// SummaryTotals preserves the legacy assessment path until materialized flags are current.
func (s *Scope) SummaryTotals(ctx context.Context) (readmodel.SummaryTotals, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := ontology.OntologyMaterializationVersion
	if s.service.Schema == nil {
		version = 0
	}
	if !s.hasOverlay() && s.service.ExactNoteMetadataRows == nil {
		result, usable, err := s.service.Store.OntologySummaryTotals(ctx, version)
		if err != nil || usable {
			return result, err
		}
	}
	if err := s.ensureNoteState(ctx); err != nil {
		return readmodel.SummaryTotals{}, err
	}
	result := readmodel.SummaryTotals{Notes: len(s.allNotePaths)}
	for _, path := range s.allNotePaths {
		if _, ok := s.typeRowsByPath[path]; ok {
			result.Typed++
		}
		if s.flagsByPath[path].HasIssues {
			result.Issues++
		}
		if s.flagsByPath[path].TypeAmbiguous {
			result.Ambiguous++
		}
	}
	return result, nil
}
