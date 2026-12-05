package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
)

func (s *Server) handlePublicGraphQLSchema(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	resp, err := s.querySchema()
	if err != nil {
		writePublicError(w, http.StatusServiceUnavailable, PublicErrorSchemaUnavailable, err)
		return
	}
	if !resp.SchemaPresent || !resp.QuerySchemaPresent || strings.TrimSpace(resp.SDL) == "" {
		writePublicError(w, http.StatusServiceUnavailable, PublicErrorSchemaUnavailable, errors.New("ontology query schema is unavailable"))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, resp.SDL)
}

func (s *Server) handlePublicGraphQL(w http.ResponseWriter, r *http.Request) {
	trace := os.Getenv("RZM_TRACE_GRAPHQL") != ""
	start := time.Now()
	last := start
	traceStep := func(label string) {
		if !trace {
			return
		}
		now := time.Now()
		log.Printf("graphql trace step=%s delta=%s total=%s", label, now.Sub(last), now.Sub(start))
		last = now
	}
	if r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	body, err := io.ReadAll(r.Body)
	traceStep("read-body")
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	defer r.Body.Close()

	var req OntologyQueryRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	req.Query = strings.TrimSpace(req.Query)
	traceStep("decode")
	if req.Query == "" {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, errMissing("query"))
		return
	}

	generation, cacheable := s.indexGeneration(r.Context())
	traceStep("generation")
	responseBody, validationGeneration, err := s.publicGraphQLBody(r.Context(), generation, cacheable, req)
	traceStep("execute")
	if err != nil {
		if errors.Is(err, errIndexInitializing) {
			w.Header().Set("Retry-After", "5")
			writePublicError(w, http.StatusServiceUnavailable, PublicErrorIndexInitializing, errIndexInitializing)
			return
		}
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	setGenerationHeader(w, generation)
	setValidationGenerationHeader(w, validationGeneration)
	_, _ = w.Write(responseBody)
	traceStep("write")
}

func (s *Server) chatOntologyQuery(ctx context.Context, args sessionmcp.OntologyQueryArgs) (string, error) {
	const maxResultBytes = 64 << 10
	ctx, cancel := context.WithTimeout(ctx, indexGateTimeout)
	defer cancel()
	generation, _ := s.indexGeneration(ctx)
	// Use the public admission and execution path without detached cache work.
	body, _, err := s.publicGraphQLBody(ctx, generation, false, OntologyQueryRequest{
		Query: args.Query, Variables: args.Variables, OperationName: args.OperationName,
	})
	switch {
	case errors.Is(err, errIndexInitializing):
		return "", errIndexInitializing
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		if len(err.Error()) > maxResultBytes {
			return "", errors.New("ontology_query failed and its error exceeds 64 KiB")
		}
		return "", err
	case len(body) > maxResultBytes:
		return "", errors.New("ontology_query result exceeds 64 KiB. Select fewer fields or request fewer records and try again")
	default:
		return string(body), nil
	}
}
