package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"

	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// Handler returns the HTTP handler for the server.
func (s *Server) Handler() http.Handler {
	return s.observeRequest(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.serveHTMLViewerHost(w, r) {
			return
		}
		if s.isHTMLViewerHost(r.Host) {
			http.NotFound(w, r)
			return
		}
		if applicationHostDenied(r, s.cfg.ApplicationOrigin) {
			writeError(w, http.StatusForbidden, errors.New("request host is not allowed"))
			return
		}
		if browserMutationOriginDenied(r, s.cfg.ApplicationOrigin) {
			writeError(w, http.StatusForbidden, errors.New("browser request origin is not allowed"))
			return
		}
		// Browser and API traffic keeps a headless runtime alive: a UI attached
		// to one must not lose its backend to the idle timer mid-session.
		if control := s.cfg.RuntimeControl; control != nil && control.Touch != nil && strings.HasPrefix(r.URL.Path, "/api/") {
			control.Touch()
		}
		s.mux.ServeHTTP(w, withWaitPreference(r))
	}))
}

func applicationHostDenied(r *http.Request, configuredApplicationOrigin string) bool {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return true
	}
	if isLoopbackHostname(requestHostname(host)) {
		// Host is the client's claim. With a non-loopback listener a LAN peer
		// can send Host: localhost, so only a loopback peer earns this pass.
		return !loopbackPeer(r)
	}
	if configuredApplicationOrigin == "" {
		return true
	}
	configured, err := url.Parse(configuredApplicationOrigin)
	if err != nil || !validHTTPOrigin(configured) {
		return true
	}
	requestOrigin := &url.URL{Scheme: configured.Scheme, Host: host}
	return !sameWebOrigin(requestOrigin, configured)
}

// loopbackPeer reports whether the request's connection comes from this machine.
func loopbackPeer(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && peer.Addr().Unmap().IsLoopback()
}

func browserMutationOriginDenied(r *http.Request, configuredApplicationOrigin string) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	if origin == "null" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || !validHTTPOrigin(parsed) {
		return true
	}
	host := strings.TrimSpace(r.Host)
	requestOrigin := &url.URL{Scheme: requestScheme(r), Host: host}
	if configuredApplicationOrigin == "" {
		return !sameWebOrigin(parsed, requestOrigin)
	}
	configured, parseErr := url.Parse(configuredApplicationOrigin)
	if parseErr != nil || !validHTTPOrigin(configured) {
		return true
	}
	if isLoopbackHostname(requestHostname(host)) {
		if !loopbackPeer(r) {
			return true
		}
		// A loopback peer may reach the server directly on a loopback Host or
		// through a local reverse proxy forwarding the configured origin.
		return !sameWebOrigin(parsed, requestOrigin) && !sameWebOrigin(parsed, configured)
	}
	return !sameWebOrigin(parsed, configured)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/v1/view-preferences", s.handleViewPreferences)
	s.mux.HandleFunc("/api/v1/view-preferences/reset", s.handleViewPreferencesReset)
	s.mux.HandleFunc("/api/v1/view-preferences/import", s.handleViewPreferencesImport)
	s.mux.HandleFunc("/api/v1/diagnostics/client", s.handleClientDiagnostics)
	s.registerRuntimeControlRoutes()
	// API endpoints
	s.mux.HandleFunc("/api/v1/status", s.handlePublicStatus)
	s.mux.HandleFunc("/api/v1/starter-readiness", s.handleStarterReadiness)
	s.mux.HandleFunc("/api/v1/starter-readiness/", s.handleStarterReadiness)
	s.mux.HandleFunc("/api/v1/capabilities", s.handlePublicCapabilities)
	s.mux.HandleFunc("/api/v1/validate", s.handleRetiredValidation)
	s.mux.HandleFunc("/api/v2/validate", s.handlePublicValidate)
	s.mux.HandleFunc("/api/v2/validate/refresh", s.handlePublicValidationRefresh)
	s.mux.HandleFunc("/api/v1/index/retry", s.handleIndexRetry)
	s.mux.HandleFunc("/api/v1/validation/diagnostics", s.handlePublicValidationDiagnostics)
	s.mux.HandleFunc("/api/v1/validation/summaries", s.handlePublicValidationSummaries)
	s.mux.HandleFunc("/api/v1/validation/groups", s.handlePublicValidationGroups)
	s.mux.HandleFunc("/api/v1/validation/repair-reviews", s.handlePublicValidationRepairReviews)
	s.mux.HandleFunc("/api/v1/validation/repair-reviews/", s.handlePublicValidationRepairReviewByID)
	s.mux.HandleFunc("/api/v1/events", s.handleGlobalEvents)
	s.mux.HandleFunc("/api/v1/nodes/preview", s.handleNodePreview)
	s.mux.HandleFunc("/api/v1/nodes/events", s.handleNodeEvents)
	s.mux.HandleFunc("/api/v1/suggest", publicGET(s.handleSuggest))
	s.mux.HandleFunc("/api/v1/find", publicGET(s.requireIndexReady(s.handleFind)))
	s.mux.HandleFunc("/api/v1/find/opens", s.handleFindOpens)
	s.mux.HandleFunc("/api/v1/search", publicGET(s.handleSearch))
	s.mux.HandleFunc("/api/v1/search/notes", publicGET(s.handleNoteSearch))
	s.mux.HandleFunc("/api/v1/graphs/global", publicGET(s.requireIndexReady(s.handleGraphGlobal)))
	s.mux.HandleFunc("/api/v1/graphs/folders", publicGET(s.requireIndexReady(s.handleGraphFolders)))
	s.mux.HandleFunc("/api/v1/graphs/local", publicGET(s.requireIndexReady(s.handleGraphLocal)))
	s.mux.HandleFunc("/api/v1/graphs/expand", publicGET(s.requireIndexReady(s.handleGraphExpand)))
	s.mux.HandleFunc("/api/v1/files/tree", publicGET(s.handleTree))
	s.mux.HandleFunc("/api/v1/files/view", publicGET(s.handleFileView))
	s.mux.HandleFunc("/api/v1/files/rendered", publicGET(s.handleRenderedFile))
	s.mux.HandleFunc("/api/v1/ontology/shape", publicGET(s.requireIndexReady(s.handleOntologyShape)))
	s.mux.HandleFunc("/api/v1/ontology/summary", publicGET(s.requireIndexReady(s.handleOntologySummary)))
	s.mux.HandleFunc("/api/v1/display-groups", publicGET(s.requireIndexReady(s.handleDisplayGroups)))
	s.mux.HandleFunc("/api/v1/ontology/atlas", publicGET(s.requireIndexReady(s.handleOntologyAtlas)))
	s.mux.HandleFunc("/api/v1/ontology/types", publicGET(s.requireIndexReady(s.handleOntologyTypes)))
	s.mux.HandleFunc("/api/v1/ontology/types/", s.requireIndexReady(s.handleOntologyTypeByName))
	s.mux.HandleFunc("/api/v1/ontology/inspect", publicGET(s.requireIndexReady(s.handleOntologyInspect)))
	s.mux.HandleFunc("/api/v1/ontology/query-schema", publicGET(s.handleOntologyQuerySchema))
	s.mux.HandleFunc("/openapi.yaml", s.handleOpenAPIYAML)
	s.mux.HandleFunc("/api/v1/graphql/schema", s.handlePublicGraphQLSchema)
	s.mux.HandleFunc("/api/v1/graphql", s.handlePublicGraphQL)
	s.mux.HandleFunc("/api/v1/query-recipes", s.handlePublicQueryRecipes)
	s.mux.HandleFunc("/api/v1/query-recipes/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(path.Clean(r.URL.Path), "/execute") {
			s.handlePublicQueryRecipeExecute(w, r)
			return
		}
		s.handlePublicQueryRecipes(w, r)
	})
	s.mux.HandleFunc("/api/v1/views", s.handlePublicViews)
	s.mux.HandleFunc("/api/v1/views/", func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean(r.URL.Path)
		if strings.HasSuffix(clean, "/execute") {
			s.requireIndexReady(s.handlePublicViewExecute)(w, r)
			return
		}
		if strings.HasSuffix(clean, "/field-candidates") {
			s.requireIndexReady(s.handlePublicViewFieldCandidates)(w, r)
			return
		}
		if strings.HasSuffix(clean, "/invocation") {
			s.handlePublicViewInvocation(w, r)
			return
		}
		if strings.HasSuffix(clean, "/save") {
			s.handlePublicViewSave(w, r)
			return
		}
		s.handlePublicViews(w, r)
	})
	s.mux.HandleFunc("/api/v1/edits", s.handlePublicEdits)
	s.mux.HandleFunc("/api/v1/edit-sessions", s.handlePublicEditSessions)
	s.mux.HandleFunc("/api/v1/edit-sessions/", s.handlePublicEditSessionByID)
	s.mux.HandleFunc("/views/", s.handleCustomViews)
	s.mux.HandleFunc("/api/v1/html-viewers", s.handleHTMLViewers)
	s.mux.HandleFunc("/api/v1/html-viewers/", s.handleHTMLViewerByID)
	s.mux.HandleFunc("/api/agent/settings", s.handleAgentSettings)
	s.mux.HandleFunc("/api/agent/skills", s.handleAgentSkills)
	s.mux.HandleFunc("/api/agent/attachments", s.handleAgentAttachments)
	s.mux.HandleFunc("/api/agent/sessions", s.handleAgentSessions)
	s.mux.HandleFunc("/api/agent/sessions/", s.handleAgentSessionByID)
	s.mux.HandleFunc("/api/v1/actions", s.handleActions)
	s.mux.HandleFunc("/api/v1/actions/", s.handleActions)
	s.mux.HandleFunc("/api/tasks", s.handleTasks)
	s.mux.HandleFunc("/api/tasks/", s.handleTasks)
	s.mux.HandleFunc("/api", rejectUnknownAPI)
	s.mux.HandleFunc("/api/", rejectUnknownAPI)

	// Static UI
	if s.assets != nil {
		s.mux.HandleFunc(kitPrefix, s.handleKit)
		root := http.FS(s.assets)
		s.mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				serveFile(w, r, root, "index.html")
				return
			}
			clean := path.Clean(r.URL.Path)
			if strings.HasPrefix(clean, "/") {
				clean = strings.TrimPrefix(clean, "/")
			}
			if shouldServeSPA(clean) {
				serveFile(w, r, root, "index.html")
				return
			}
			if wantsHTMLDocument(r) {
				if _, err := fs.Stat(s.assets, clean); err != nil {
					writeNotFoundPage(w, r)
					return
				}
			}
			if strings.HasPrefix(clean, "assets/") {
				// Vite names every file here by its content hash.
				w = immutableOnOK{w}
			}
			serveFile(w, r, root, clean)
		}))
	}
}

const (
	kitPrefix             = "/kit/v1/"
	immutableCacheControl = "public, max-age=31536000, immutable"
)

// immutableOnOK marks only a whole, successful response as immutable. A miss, a
// failed precondition or a partial range must not be kept for a year.
type immutableOnOK struct{ http.ResponseWriter }

func (w immutableOnOK) WriteHeader(status int) {
	if status == http.StatusOK {
		w.Header().Set("Cache-Control", immutableCacheControl)
	}
	w.ResponseWriter.WriteHeader(status)
}

// kitBase is the build-stamped kit prefix the view shell references
// (SPEC-0136 R5).
func (s *Server) kitBase() string { return kitPrefix + s.kitStamp() + "/" }

// kitStamp hashes the embedded kit, so it changes exactly when any kit file
// does and a copy cached under it can be immutable.
func (s *Server) kitStamp() string {
	s.kitBuildOnce.Do(func() {
		h := sha256.New()
		if s.assets != nil {
			_ = fs.WalkDir(s.assets, "kit/v1", func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				data, err := fs.ReadFile(s.assets, name)
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
				h.Write(data)
				return nil
			})
		}
		s.kitBuild = hex.EncodeToString(h.Sum(nil))[:16]
	})
	return s.kitBuild
}

// handleKit serves /kit/v1/<build>/<file> as immutable, and /kit/v1/<file>,
// which pages written before the stamp still use, revalidated by the build.
func (s *Server) handleKit(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(path.Clean(r.URL.Path), kitPrefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	stamp := s.kitStamp()
	cacheControl, etag := "no-cache", `"`+stamp+`"`
	if file, stamped := strings.CutPrefix(rest, stamp+"/"); stamped {
		rest, cacheControl, etag = file, immutableCacheControl, ""
	}
	name := "kit/v1/" + rest
	if info, err := fs.Stat(s.assets, name); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", cacheControl)
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	serveFile(w, r, http.FS(s.assets), name)
}

func rejectUnknownAPI(w http.ResponseWriter, r *http.Request) {
	writePublicError(w, http.StatusNotFound, PublicErrorNotFound, fmt.Errorf("api route %q not found", r.URL.Path))
}

func publicGET(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
			return
		}
		handler(w, r)
	}
}

func (s *Server) attachWatchHub(hub *watchhub.Hub) {
	if s == nil {
		return
	}
	s.watchHubMu.Lock()
	defer s.watchHubMu.Unlock()
	if s.closed {
		return
	}
	if s.watchHubUnsub != nil {
		s.watchHubUnsub()
		s.watchHubUnsub = nil
	}
	if hub == nil || s.nodeEvents == nil {
		return
	}
	s.watchHubUnsub = hub.Subscribe(
		"web-ontology-events",
		watchhub.Filter{
			IncludeFiles: true,
		},
		func(ctx context.Context, events []watchhub.WatchEvent) {
			s.handleWatchHubEvents(ctx, events)
		},
		func(ctx context.Context, ev watchhub.StaleEvent) {
			s.invalidateNoteCaches()
			s.invalidateNodeProjectionCache()
			s.nodeEvents.PublishStaleAll("filesystem", fmt.Sprintf("watchhub:%s", ev.Reason))
		},
	)
}

func shouldServeSPA(clean string) bool {
	if clean == "" || clean == "." {
		return true
	}
	base := path.Base(clean)
	return !strings.Contains(base, ".")
}

func wantsHTMLDocument(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html")
}

func writeNotFoundPage(w http.ResponseWriter, r *http.Request) {
	report := "Status: 404 Not Found"
	if id := diagnostics.OperationFromContext(r.Context()).ID; id != "" {
		report += "\nRequest ID: " + id
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = fmt.Fprintf(w, notFoundPage, html.EscapeString(report))
}

const notFoundPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Page not found · Rhizome</title>
<style>
:root{color-scheme:light dark}
body{margin:0;min-height:100vh;display:grid;place-items:center;font:16px/1.5 system-ui,sans-serif;background:Canvas;color:CanvasText}
main{max-width:34rem;padding:2rem}
h1{font-size:1.5rem;margin:0 0 .5rem}
h2{font-size:1rem;margin:2rem 0 .25rem}
a{color:LinkText}
pre{margin:.5rem 0 0;padding:.75rem 1rem;border:1px solid GrayText;border-radius:.5rem;overflow:auto;-webkit-user-select:all;user-select:all}
</style>
</head>
<body>
<main>
<h1>Page not found</h1>
<p>Nothing is served at this address. The link may name a note by its file path instead of its Rhizome page, or the file may have moved.</p>
<p><a href="/notes">Open Notes</a></p>
<h2>Report</h2>
<p>Click the block to select it, then copy it into a bug report.</p>
<pre>%s</pre>
</main>
</body>
</html>
`
