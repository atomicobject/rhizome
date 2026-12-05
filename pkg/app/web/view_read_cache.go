package web

import (
	"context"
	"encoding/json"
	"strconv"

	appviews "github.com/atomicobject/rhizome/pkg/app/views"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

// cachedViewExecution executes a configured view without an edit session
// through the read cache, keyed on the generation and the whole execution
// request (SPEC-0136 R4). Query-recipe views are executed once per concurrent
// burst but never stored: a recipe file edit moves no generation component.
// Executions whose answer depends on the clock or on the caller (a filter
// bound to the current user) are never stored either.
func (s *Server) cachedViewExecution(ctx context.Context, generation string, cacheable bool, viewID string, req appviews.ExecuteRequest) ([]byte, string, error) {
	req.EditSession = nil
	encoded, err := json.Marshal(req)
	if err != nil {
		return nil, "", err
	}
	queryHash := readQueryHash("view", viewID)
	run := func(ctx context.Context) ([]byte, string, bool, error) {
		valGen, _ := s.validationGenerationToken(ctx)
		service, err := s.configuredViewsService(ctx, nil)
		if err != nil {
			return nil, "", false, err
		}
		resp, err := service.Execute(ctx, viewID, req)
		if err != nil {
			return nil, "", false, err
		}
		body, err := encodeJSONBody(resp)
		if err != nil {
			return nil, "", false, err
		}
		respValGen := ""
		if resp.ValidationDependent {
			respValGen = valGen
		}
		storable := resp.View.Source.Kind != viewconfig.SourceKindQueryRecipe && !resp.ClockDependent && !resp.CallerDependent && !resp.ValidationDependent && s.readStillCurrent(ctx, generation)
		return body, respValGen, storable, nil
	}
	if !cacheable {
		s.reads.bypass(queryHash)
		body, valGen, _, err := run(ctx)
		return body, valGen, err
	}
	key := readCacheKey(generation, "view", viewID, string(encoded), strconv.FormatBool(req.PageSet))
	body, respValGen, err := s.reads.doWithMeta(ctx, key, queryHash, run)
	if err == nil && respValGen != "" {
		if currentValGen, _ := s.validationGenerationToken(ctx); respValGen != currentValGen {
			// Joined a validation-dependent flight started at an older validation
			// generation; rerun on this caller's context so the response cannot
			// roll the client's validation generation backward.
			body, respValGen, _, err = run(ctx)
		}
	}
	return body, respValGen, err
}
