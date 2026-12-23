package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"

	appviews "github.com/atomicobject/rhizome/pkg/app/views"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

const maxPublicViewExecuteBodyBytes = 1 << 20

var errInvalidEditSessionRead = errors.New("invalid edit session read")

func (s *Server) handlePublicViews(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	setGenerationHeader(w, s.IndexGeneration(r.Context()))
	clean := path.Clean(r.URL.Path)
	if clean == "/api/v1/views" {
		catalog, err := s.publicViewsCatalog(r.Context())
		if err != nil {
			writePublicError(w, http.StatusInternalServerError, PublicErrorInternal, err)
			return
		}
		writeJSON(w, http.StatusOK, catalog)
		return
	}
	viewID, action, err := parsePublicViewPath(clean)
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	if action != "" {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	service, err := s.configuredViewsService(r.Context(), nil)
	if err != nil {
		writePublicError(w, http.StatusInternalServerError, PublicErrorInternal, err)
		return
	}
	entry, err := service.View(r.Context(), viewID)
	if err != nil {
		if errors.Is(err, appviews.ErrViewNotFound) {
			writePublicError(w, http.StatusNotFound, PublicErrorNotFound, err)
			return
		}
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handlePublicViewFieldCandidates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	viewID, _, err := parsePublicViewPath(path.Clean(r.URL.Path))
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	var overlay *ontologyquery.ReadOverlay
	if r.Method == http.MethodPost {
		var ok bool
		if overlay, ok = s.readOverlayForStagedRead(w, r); !ok {
			return
		}
	} else {
		// GET keeps the older server-held session id form for existing clients.
		overlay, err = s.readOverlayForEditSession(r.Context(), &EditSessionReadRequest{SessionID: strings.TrimSpace(r.URL.Query().Get("editSessionId"))})
		if err != nil {
			writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
			return
		}
	}
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 50)
	if limit > 200 {
		limit = 200
	}
	req := appviews.FieldCandidatesRequest{
		Field: strings.TrimSpace(r.URL.Query().Get("field")),
		Query: strings.TrimSpace(r.URL.Query().Get("q")),
		Limit: limit,
	}
	resp, err := answerFromView(r.Context(), s, overlay, viewID, appviews.ExecuteRequest{}, []string{req.Field}, func(view admittedView) (appviews.FieldCandidatesResponse, error) {
		return view.service.FieldCandidates(r.Context(), viewID, req)
	})
	if err != nil {
		writePublicViewExecutionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func parsePositiveInt(raw string, fallback int) int {
	var value int
	if _, err := fmt.Sscanf(strings.TrimSpace(raw), "%d", &value); err != nil || value <= 0 {
		return fallback
	}
	return value
}

func (s *Server) handlePublicViewExecute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	viewID, action, err := parsePublicViewPath(path.Clean(r.URL.Path))
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	if action != "execute" {
		writePublicError(w, http.StatusNotFound, PublicErrorNotFound, errors.New("view action not found"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPublicViewExecuteBodyBytes)
	defer r.Body.Close()
	var req appviews.ExecuteRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writePublicError(w, http.StatusRequestEntityTooLarge, PublicErrorBadRequest, err)
				return
			}
			writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
			return
		}
	}
	generation, cacheable := s.indexGeneration(r.Context())
	setGenerationHeader(w, generation)
	overlayReq, err := publicViewEditSessionRequest(req.EditSession)
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	if overlayReq == nil {
		body, valGen, err := s.cachedViewExecution(r.Context(), generation, cacheable, viewID, req)
		if err != nil {
			writePublicViewExecutionError(w, err)
			return
		}
		setValidationGenerationHeader(w, valGen)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	s.reads.bypass(readQueryHash("view", viewID))
	valGen, _ := s.validationGenerationToken(r.Context())
	overlay, err := s.readOverlayForEditSession(r.Context(), overlayReq)
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	resp, err := answerFromView(r.Context(), s, overlay, viewID, req, nil, func(view admittedView) (appviews.ExecuteResponse, error) {
		return view.service.Execute(r.Context(), viewID, req)
	})
	if err != nil {
		writePublicViewExecutionError(w, err)
		return
	}
	if resp.ValidationDependent {
		setValidationGenerationHeader(w, valGen)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handlePublicViewSave writes view state to .rhizome/views (SPEC-0112). The
// server-wide host and browser-origin guards cover it like other mutations.
func (s *Server) handlePublicViewSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	viewID, action, err := parsePublicViewPath(path.Clean(r.URL.Path))
	if err != nil || action != "save" {
		writePublicError(w, http.StatusNotFound, PublicErrorNotFound, errors.New("view action not found"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPublicViewExecuteBodyBytes)
	defer r.Body.Close()
	var req appviews.SaveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	service, err := s.configuredViewsService(r.Context(), nil)
	if err != nil {
		writePublicError(w, http.StatusInternalServerError, PublicErrorInternal, err)
		return
	}
	resp, err := service.Save(r.Context(), viewID, req)
	if errors.Is(err, appviews.ErrSaveConflict) {
		writePublicError(w, http.StatusConflict, PublicErrorConflict, err)
		return
	}
	if err != nil {
		writePublicViewExecutionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) publicViewsCatalog(ctx context.Context) (appviews.Catalog, error) {
	service, err := s.configuredViewsService(ctx, nil)
	if err != nil {
		return appviews.Catalog{}, err
	}
	return service.Catalog(ctx)
}

// configuredViewsService reads view definitions against the schema on disk.
// Executions go through answerFromView instead, which admits a schema that
// matches the published rows.
func (s *Server) configuredViewsService(ctx context.Context, overlay *ontologyquery.ReadOverlay) (*appviews.Service, error) {
	defs, err := s.ontologyDefinitions()
	if err != nil {
		return nil, err
	}
	return s.viewsService(defs, s.runtime.Intel(), overlay)
}

func (s *Server) viewsService(defs *ontologyDefinitions, store *semdb.Store, overlay *ontologyquery.ReadOverlay) (*appviews.Service, error) {
	noteReader := s.defaultOntologyNoteReader()
	deps, err := s.ontologyQueryDeps(defs, store, noteReader, nil)
	if err != nil {
		return nil, err
	}
	opts := appviews.ServiceOptions{
		QueryRecipes: s.queryRecipes,
		VaultPath:    s.cfg.VaultPath,
		VaultDef:     deps.VaultDef,
		NoteReader:   noteReader,
		QueryDeps:    deps,
		ReadOverlay:  overlay,
		Bundled:      BundledViews(s.assets),
	}
	if defs != nil {
		opts.Schema, opts.ExecSchema = defs.schema, defs.exec
	}
	// A nil *Store in the interface would pass the service's nil checks.
	if store != nil {
		opts.Store = store
	}
	return appviews.New(opts), nil
}

// admittedView is a views service whose schema matches the rows it reads.
type admittedView struct {
	admittedIndex
	service *appviews.Service
}

// answerFromView runs one read of a view's rows with an admitted schema. req
// and also name what the read needs besides the view's own fields.
func answerFromView[T any](ctx context.Context, s *Server, overlay *ontologyquery.ReadOverlay, viewID string, req appviews.ExecuteRequest, also []string, run func(admittedView) (T, error)) (T, error) {
	return answerFromIndex(ctx, s, func() (admittedView, admittedIndex, error) {
		admitted, err := s.admitView(ctx, overlay, viewID, req, also)
		return admitted, admitted.admittedIndex, err
	}, run)
}

func (s *Server) admitView(ctx context.Context, overlay *ontologyquery.ReadOverlay, viewID string, req appviews.ExecuteRequest, also []string) (admittedView, error) {
	store := s.runtime.Intel()
	undeclared := func(defs *ontologyDefinitions) ([]string, error) {
		service, err := s.viewsService(defs, store, overlay)
		if err != nil {
			return nil, err
		}
		return service.UndeclaredNames(ctx, viewID, req, also...)
	}
	accept := func(defs *ontologyDefinitions) (bool, error) {
		missing, err := undeclared(defs)
		if err != nil {
			return false, err
		}
		// Views tolerate a name no schema declares. A name only the schema on
		// disk declares needs that schema's rows.
		current, err := s.ontologyDefinitions()
		if err != nil || current == nil || current == defs || len(missing) == 0 {
			return false, nil
		}
		stillMissing, err := undeclared(current)
		if err != nil {
			return false, nil
		}
		for _, name := range missing {
			if !slices.Contains(stillMissing, name) {
				return false, fmt.Errorf("%w: %q is not in the published schema", appviews.ErrInvalidRequest, name)
			}
		}
		return false, nil
	}
	var admitted admittedIndex
	defs, err := s.ontologyDefinitions()
	if err == nil && (defs == nil || store == nil) {
		// Without a schema or an index, a view reads notes only.
		admitted = admittedIndex{admission: admitCurrent, defs: defs, store: store, rowless: true}
	} else if admitted, err = s.awaitIndex(ctx, indexRead{accept: accept, currentOnly: overlay != nil}); err != nil {
		return admittedView{}, err
	}
	service, err := s.viewsService(admitted.defs, admitted.store, overlay)
	return admittedView{admittedIndex: admitted, service: service}, err
}

func publicViewEditSessionRequest(req *appviews.EditSessionRequest) (*EditSessionReadRequest, error) {
	if req == nil || req.IsZero() {
		return nil, nil
	}
	out := &EditSessionReadRequest{
		ID:        req.ID,
		SessionID: req.SessionID,
	}
	if len(req.Snapshot) > 0 {
		var snapshot OntologyEditSessionSnapshot
		if err := json.Unmarshal(req.Snapshot, &snapshot); err != nil {
			return nil, err
		}
		out.Snapshot = &snapshot
	}
	return out, nil
}

func writePublicViewExecutionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errIndexInitializing):
		w.Header().Set("Retry-After", "5")
		writePublicError(w, http.StatusServiceUnavailable, PublicErrorIndexInitializing, errIndexInitializing)
	case errors.Is(err, appviews.ErrViewNotFound):
		writePublicError(w, http.StatusNotFound, PublicErrorNotFound, err)
	case errors.Is(err, appviews.ErrInvalidView), errors.Is(err, appviews.ErrUnsupportedVariant), errors.Is(err, appviews.ErrInvalidRequest):
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
	default:
		writePublicError(w, http.StatusInternalServerError, PublicErrorInternal, err)
	}
}

func parsePublicViewPath(urlPath string) (viewID string, action string, err error) {
	const prefix = "/api/v1/views/"
	if !strings.HasPrefix(urlPath, prefix) {
		return "", "", errors.New("invalid view route")
	}
	rest := strings.Trim(strings.TrimPrefix(urlPath, prefix), "/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		return "", "", errMissing("id")
	}
	if len(parts) > 2 {
		return "", "", errors.New("invalid view route")
	}
	if len(parts) == 2 {
		action = strings.TrimSpace(parts[1])
	}
	return strings.TrimSpace(parts[0]), action, nil
}

func configuredViewsGeneration(catalog appviews.Catalog) string {
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return hashString(fmt.Sprintf("%d:%d", len(catalog.Views), len(catalog.Issues)))
	}
	return hashString(string(encoded))
}
