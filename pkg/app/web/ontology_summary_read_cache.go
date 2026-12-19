package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
)

const ontologySummaryCacheKind = "ontology-summary"

// cachedOntologySummaryBody serves GET /api/v1/ontology/summary through the
// server read cache keyed on the current index generation, full schema hash,
// and active store handle. Rebuilding, error, unready, schema-less,
// query-schema-failed, write-open, or mid-transition summaries bypass the
// cache and are never stored.
func (s *Server) cachedOntologySummaryBody(ctx context.Context) ([]byte, string, error) {
	generation, cacheable := s.indexGeneration(ctx)
	queryHash := readQueryHash(ontologySummaryCacheKind)
	direct := func() ([]byte, string, error) {
		if s.reads != nil {
			s.reads.bypass(queryHash)
		}
		resp, err := s.ontologySummary(ctx)
		if err != nil {
			return nil, generation, err
		}
		body, err := encodeJSONBody(resp)
		return body, generation, err
	}
	if !cacheable || s.reads == nil || s.runtime == nil || !s.runtime.IndexReady() {
		return direct()
	}
	store := s.runtime.Intel()
	if store == nil {
		return direct()
	}
	defs, err := s.ontologyDefinitions()
	if err != nil || defs == nil || defs.schema == nil || strings.TrimSpace(defs.schema.Hash) == "" || defs.exec == nil || defs.execErr != nil {
		return direct()
	}
	schemaHash := defs.schema.Hash
	ready, err := store.OntologySummarySnapshotReady(ctx, schemaHash, ontology.OntologyMaterializationVersion)
	if err != nil || !ready {
		return direct()
	}
	storeIdentity := fmt.Sprintf("%p", store)
	key := readCacheKey(generation, ontologySummaryCacheKind, schemaHash, storeIdentity)
	body, err := s.reads.do(ctx, key, queryHash, func(ctx context.Context) ([]byte, bool, error) {
		resp, err := s.ontologySummary(ctx)
		if err != nil {
			return nil, false, err
		}
		body, err := encodeJSONBody(resp)
		if err != nil {
			return nil, false, err
		}
		readyAfter, readyErr := store.OntologySummarySnapshotReady(ctx, schemaHash, ontology.OntologyMaterializationVersion)
		storable := readyErr == nil &&
			readyAfter &&
			s.runtime.Intel() == store &&
			!resp.Rebuilding &&
			resp.SchemaPresent &&
			resp.QuerySchemaPresent &&
			resp.QuerySchemaError == "" &&
			resp.SchemaHash == schemaHash &&
			s.readStillCurrent(ctx, generation)
		return body, storable, nil
	})
	return body, generation, err
}

func (s *Server) cachedOntologySummary(ctx context.Context) (OntologySummaryResponse, string, error) {
	body, generation, err := s.cachedOntologySummaryBody(ctx)
	if err != nil {
		return OntologySummaryResponse{}, generation, err
	}
	var resp OntologySummaryResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return OntologySummaryResponse{}, generation, err
	}
	return resp, generation, nil
}
