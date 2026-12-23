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
//
// An execution from the previous index is never stored either. It carries the
// generation read before it ran, so clients read it again after publication.
func (s *Server) cachedViewExecution(ctx context.Context, generation string, cacheable bool, viewID string, req appviews.ExecuteRequest) ([]byte, string, error) {
	req.EditSession = nil
	encoded, err := json.Marshal(req)
	if err != nil {
		return nil, "", err
	}
	type viewAnswer struct {
		body   []byte
		valGen string
	}
	answer, err := answerFromView(ctx, s, nil, viewID, req, nil, func(view admittedView) (viewAnswer, error) {
		body, valGen, err := s.executeAdmittedView(ctx, view, generation, cacheable, viewID, req, string(encoded))
		return viewAnswer{body, valGen}, err
	})
	return answer.body, answer.valGen, err
}

func (s *Server) executeAdmittedView(ctx context.Context, view admittedView, generation string, cacheable bool, viewID string, req appviews.ExecuteRequest, encoded string) ([]byte, string, error) {
	queryHash := readQueryHash("view", viewID)
	run := func(ctx context.Context) ([]byte, string, bool, error) {
		valGen, _ := s.validationGenerationToken(ctx)
		resp, err := view.service.Execute(ctx, viewID, req)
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
	if !cacheable || view.admission != admitCurrent {
		s.reads.bypass(queryHash)
		body, valGen, _, err := run(ctx)
		return body, valGen, err
	}
	schemaHash := ""
	if view.defs != nil {
		schemaHash = view.defs.schema.SourceHash
	}
	key := readCacheKey(generation, "view", schemaHash, viewID, encoded, strconv.FormatBool(req.PageSet))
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
