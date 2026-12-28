package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/search/semantic"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// recordTextStore is the indexed lexical read behind the embedded-root text selector.
type recordTextStore interface {
	SearchRecordNodeIDsByText(ctx context.Context, text string, typeNames []string, limit int) ([]semdb.RecordTextHit, error)
}

type recordTextPendingStore interface {
	SearchRecordNodeIDsByTextWithPending(ctx context.Context, text string, typeNames []string, limit int) (semdb.RecordTextSearchResult, error)
}

// textEmbeddedNodes returns the type's embedded records whose indexed text
// contains every word, ranked by BM25 relevance.
func (e *executor) textEmbeddedNodes(ctx context.Context, text, typeFilter string, first int) (rootPage[*sectionRecord], error) {
	concreteTypes := e.possibleConcreteTypes(typeFilter)
	var hits []semdb.RecordTextHit
	var pending semdb.TextSearchPending
	if pendingStore, ok := e.deps.Store.(recordTextPendingStore); ok {
		res, err := pendingStore.SearchRecordNodeIDsByTextWithPending(ctx, text, concreteTypes, first)
		if err != nil {
			return rootPage[*sectionRecord]{}, err
		}
		hits, pending = res.Hits, res.Pending
	} else if store, ok := e.deps.Store.(recordTextStore); ok {
		var err error
		hits, err = store.SearchRecordNodeIDsByText(ctx, text, concreteTypes, first)
		if err != nil {
			return rootPage[*sectionRecord]{}, err
		}
	} else {
		return rootPage[*sectionRecord]{}, fmt.Errorf("text search is unavailable")
	}
	nodeIDs := make([]string, 0, len(hits))
	for _, hit := range hits {
		nodeIDs = append(nodeIDs, hit.NodeID)
	}
	records, err := e.embeddedRecordsForNodeIDs(ctx, nodeIDs, typeFilter)
	if err != nil {
		return rootPage[*sectionRecord]{}, err
	}
	page := rootPage[*sectionRecord]{
		records:            records,
		candidateBound:     len(hits) >= first,
		publicationPending: pending.Unbounded,
	}
	seenUnavailable := make(map[string]bool)
	if len(records) < len(hits) {
		returnedIDs := make(map[string]bool, len(records))
		for _, record := range records {
			if record != nil {
				returnedIDs[record.catalogNodeID] = true
			}
		}
		for _, hit := range hits {
			if !returnedIDs[hit.NodeID] && hit.NotePath != "" && !seenUnavailable[hit.NotePath] && !e.deps.ReadOverlay.TouchesPath(hit.NotePath) {
				seenUnavailable[hit.NotePath] = true
				page.unavailablePaths = append(page.unavailablePaths, hit.NotePath)
			}
		}
	}
	if extra := e.pendingTextUnavailablePaths(pending, typeFilter, concreteTypes, nil, seenUnavailable); len(extra) > 0 {
		page.unavailablePaths = append(page.unavailablePaths, extra...)
	}
	return page, ctx.Err()
}

// semanticEmbeddedNodes runs a type-scoped semantic survey over ontology_node
// chunks for the requested embedded type or homogeneous RECORD interface.
func (e *executor) semanticEmbeddedNodes(ctx context.Context, queryTerms []string, typeFilter string, first int) ([]*sectionRecord, error) {
	if err := e.semanticUnavailable(); err != nil {
		return nil, err
	}
	results, err := e.deps.SemanticSearcher.SurveyNodesByType(ctx, semantic.SurveyNodesByTypeRequest{
		QueryTerms: queryTerms,
		TypeNames:  e.possibleConcreteTypes(typeFilter),
		K:          first,
	})
	if err != nil {
		return nil, err
	}
	nodeIDs := make([]string, 0, len(results))
	seen := make(map[string]struct{}, len(results))
	for _, result := range results {
		nodeID := strings.TrimSpace(result.NodeID)
		if nodeID == "" {
			continue
		}
		if _, ok := seen[nodeID]; ok {
			continue
		}
		seen[nodeID] = struct{}{}
		nodeIDs = append(nodeIDs, nodeID)
	}
	return e.embeddedRecordsForNodeIDs(ctx, nodeIDs, typeFilter)
}

func (e *executor) embeddedRecordsForNodeIDs(ctx context.Context, nodeIDs []string, typeFilter string) ([]*sectionRecord, error) {
	if len(nodeIDs) == 0 {
		return []*sectionRecord{}, nil
	}
	rowsByID, err := e.deps.Store.OntologyNodesByIDs(ctx, nodeIDs)
	if err != nil {
		return nil, err
	}
	ordered := make([]readmodel.NodeRow, 0, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		row, ok := rowsByID[nodeID]
		if !ok || row.NodeKind != string(ontology.NodeKindEmbedded) {
			continue
		}
		if typeFilter != "" && !e.typeMatchesOrImplements(row.TypeName, typeFilter) {
			continue
		}
		ordered = append(ordered, row)
	}
	if len(ordered) == 0 {
		return []*sectionRecord{}, nil
	}
	return e.sectionRecordsFromCatalogRows(ctx, ordered)
}
