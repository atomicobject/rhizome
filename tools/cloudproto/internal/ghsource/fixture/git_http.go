package fixture

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

func (f *Fixture) checkRepoAccessLocked(repoIDStr, authKind string, principal any, requireContents bool) *apiResp {
	if repoIDStr != strconv.FormatInt(f.binding.RepoID, 10) || f.repoDeleted {
		r := f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
		return &r
	}
	if f.installationDeleted || f.installationSuspended {
		r := f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "Installation unavailable"}, nil)
		return &r
	}
	if !f.installationRepos[f.binding.RepoID] {
		r := f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Repository removed from installation"}, nil)
		return &r
	}
	switch authKind {
	case "installation":
		inst := principal.(*mintedInstToken)
		if !inst.repoIDs[f.binding.RepoID] {
			r := f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
			return &r
		}
		if requireContents && inst.permissions["contents"] != "read" && inst.permissions["contents"] != "write" {
			r := f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "Contents permission required"}, nil)
			return &r
		}
		return nil
	case "user":
		u := principal.(*fixtureUser)
		if u.suspended || !u.inInstallation || !u.pull {
			r := f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
			return &r
		}
		if requireContents && (!u.hasContentsPerm || (u.contentsPermission != "read" && u.contentsPermission != "write")) {
			r := f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "Contents permission required"}, nil)
			return &r
		}
		return nil
	default:
		r := f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "Unsupported token"}, nil)
		return &r
	}
}

func (f *Fixture) repoPayloadLocked(pullPerm bool) map[string]any {
	return map[string]any{
		"id":             f.binding.RepoID,
		"name":           f.repoName,
		"full_name":      f.FullName(),
		"default_branch": f.binding.Branch,
		"private":        true,
		"disabled":       f.repoDisabled,
		"owner":          map[string]any{"id": f.currentOwnerID, "login": f.ownerLogin},
		"permissions":    map[string]any{"pull": pullPerm, "push": false, "admin": false},
	}
}

func (f *Fixture) handleRepoRoutesLocked(rest, authKind string, principal any) apiResp {
	parts := strings.SplitN(rest, "/", 3)
	repoIDStr := parts[0]

	if len(parts) == 1 {
		if denied := f.checkRepoAccessLocked(repoIDStr, authKind, principal, false); denied != nil {
			return *denied
		}
		pullPerm := true
		if authKind == "user" {
			pullPerm = principal.(*fixtureUser).pull
		}
		return f.jsonRespLocked(http.StatusOK, f.repoPayloadLocked(pullPerm), nil)
	}

	if len(parts) == 2 && parts[1] == "branches" {
		if denied := f.checkRepoAccessLocked(repoIDStr, authKind, principal, true); denied != nil {
			return *denied
		}
		branches := []any{}
		if !f.branchDeleted && !f.branchDeletedOverride && f.head != "" {
			branches = append(branches, map[string]any{"name": f.binding.Branch, "commit": map[string]any{"sha": f.head}})
		}
		return f.jsonRespLocked(http.StatusOK, branches, nil)
	}
	if len(parts) < 3 {
		return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
	}
	subresource, subvalue := parts[1], parts[2]
	if denied := f.checkRepoAccessLocked(repoIDStr, authKind, principal, true); denied != nil {
		return *denied
	}
	if f.originDir != "" && f.followOrigin && !f.branchDeletedOverride {
		f.syncHeadFromOriginLocked()
	}

	switch subresource {
	case "branches":
		if subvalue != f.binding.Branch || f.branchDeleted || f.branchDeletedOverride || f.head == "" {
			return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Branch not found"}, nil)
		}
		return f.jsonRespLocked(http.StatusOK, map[string]any{
			"name":   f.binding.Branch,
			"commit": map[string]any{"sha": f.head},
		}, nil)
	case "commits":
		if !f.commitExistsLocked(subvalue) {
			return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Commit not found"}, nil)
		}
		return f.jsonRespLocked(http.StatusOK, map[string]any{"sha": subvalue}, nil)
	case "compare":
		idx := strings.Index(subvalue, "...")
		if idx < 0 {
			return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
		}
		baseSHA, headSHA := subvalue[:idx], subvalue[idx+3:]
		if !f.commitExistsLocked(baseSHA) || !f.commitExistsLocked(headSHA) {
			return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
		}
		status, ahead, behind, mergeBase := f.compareCommitsLocked(baseSHA, headSHA)
		return f.jsonRespLocked(http.StatusOK, map[string]any{
			"status":            status,
			"ahead_by":          ahead,
			"behind_by":         behind,
			"base_commit":       map[string]any{"sha": baseSHA},
			"merge_base_commit": map[string]any{"sha": mergeBase},
		}, nil)
	default:
		return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
	}
}

func (f *Fixture) commitExistsLocked(sha string) bool {
	if ghsource.ValidateSHA(sha) != nil {
		return false
	}
	if f.originDir != "" {
		env := cleanGitEnv(f.gitHomeDir)
		out, err := runOriginGit(f.gitBin, env, "--git-dir", f.originDir, "cat-file", "-t", sha)
		if err == nil && strings.TrimSpace(out) == "commit" {
			return true
		}
	}
	return f.knownCommits[sha]
}

func (f *Fixture) compareCommitsLocked(baseSHA, headSHA string) (string, int, int, string) {
	if baseSHA == headSHA {
		return "identical", 0, 0, baseSHA
	}
	if f.originDir != "" {
		env := cleanGitEnv(f.gitHomeDir)
		out, err := runOriginGit(f.gitBin, env, "--git-dir", f.originDir, "merge-base", baseSHA, headSHA)
		if err != nil {
			return "diverged", 1, 1, baseSHA
		}
		mb := strings.TrimSpace(out)
		if mb == baseSHA {
			cntOut, _ := runOriginGit(f.gitBin, env, "--git-dir", f.originDir, "rev-list", "--count", baseSHA+".."+headSHA)
			cnt, _ := strconv.Atoi(strings.TrimSpace(cntOut))
			return "ahead", cnt, 0, mb
		}
		if mb == headSHA {
			cntOut, _ := runOriginGit(f.gitBin, env, "--git-dir", f.originDir, "rev-list", "--count", headSHA+".."+baseSHA)
			cnt, _ := strconv.Atoi(strings.TrimSpace(cntOut))
			return "behind", 0, cnt, mb
		}
		return "diverged", 1, 1, mb
	}

	bi, hi := -1, -1
	for i, sha := range f.lineage {
		if sha == baseSHA {
			bi = i
		}
		if sha == headSHA {
			hi = i
		}
	}
	if bi >= 0 && hi >= 0 {
		if bi < hi {
			return "ahead", hi - bi, 0, baseSHA
		}
		if bi > hi {
			return "behind", 0, bi - hi, headSHA
		}
		return "identical", 0, 0, baseSHA
	}
	return "diverged", 1, 1, headSHA
}

func (f *Fixture) serveGitHTTP(w http.ResponseWriter, r *http.Request) {
	f.invokeHook(r.Method, r.URL.Path)

	expectedPrefix := "/git/" + f.FullName() + ".git/"
	if !strings.HasPrefix(r.URL.Path, expectedPrefix) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	f.mu.Lock()
	outage := f.outage
	var fault *activeFault
	if !outage {
		fault = f.checkFaultLocked(r.URL.Path)
	}
	f.mu.Unlock()

	if fault != nil && fault.delay > 0 {
		time.Sleep(fault.delay)
	}

	f.mu.Lock()
	if outage {
		f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "git_outage", http.StatusServiceUnavailable})
		f.mu.Unlock()
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	if fault != nil {
		f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "git_fault", fault.status})
		f.mu.Unlock()
		for k, v := range fault.headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(fault.status)
		_, _ = w.Write(fault.body)
		return
	}
	if f.originDir == "" || f.repoDeleted || f.repoDisabled || !f.installationRepos[f.binding.RepoID] || f.currentOwnerID != f.binding.OwnerID {
		f.mu.Unlock()
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if f.installationDeleted || f.installationSuspended {
		f.mu.Unlock()
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !f.verifyGitBasicAuthLocked(r.Header.Get("Authorization")) {
		f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "git_unauth", http.StatusUnauthorized})
		f.mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	originDir := f.originDir
	backendPath := f.gitHTTPBackend
	f.mu.Unlock()

	subpath := strings.TrimPrefix(r.URL.Path, expectedPrefix)
	switch {
	case r.Method == http.MethodGet && subpath == "info/refs":
		if r.URL.Query().Get("service") != "git-upload-pack" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	case r.Method == http.MethodPost && subpath == "git-upload-pack":
	default:
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	projectRoot := filepath.Dir(originDir)
	repoBase := filepath.Base(originDir)

	reqCopy := r.Clone(r.Context())
	reqCopy.Header = r.Header.Clone()
	reqCopy.Header.Del("Authorization")
	reqCopy.URL.Path = "/git/" + repoBase + "/" + subpath
	reqCopy.URL.RawPath = ""

	env := append(cleanGitEnv(f.gitHomeDir),
		"GIT_PROJECT_ROOT="+projectRoot,
		"GIT_HTTP_EXPORT_ALL=1",
	)
	handler := &cgi.Handler{
		Path:   backendPath,
		Dir:    projectRoot,
		Root:   "/git",
		Env:    env,
		Stderr: io.Discard,
	}

	rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	handler.ServeHTTP(rec, reqCopy)

	f.mu.Lock()
	f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "git_installation", rec.status})
	f.mu.Unlock()
}

func (f *Fixture) verifyGitBasicAuthLocked(authHeader string) bool {
	if !strings.HasPrefix(authHeader, "Basic ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(authHeader, "Basic ")))
	if err != nil {
		return false
	}
	decoded := string(raw)
	colon := strings.IndexByte(decoded, ':')
	if colon < 0 {
		return false
	}
	user, pass := decoded[:colon], decoded[colon+1:]
	if user != "x-access-token" {
		return false
	}
	inst, ok := f.instTokens[pass]
	if !ok || inst.revoked || !f.clock().Before(inst.expiresAt) {
		return false
	}
	if !inst.repoIDs[f.binding.RepoID] {
		return false
	}
	return inst.permissions["contents"] == "read"
}

func findGitHTTPBackend(gitBin string) (string, error) {
	out, err := runOriginGit(gitBin, cleanGitEnv(os.TempDir()), "--exec-path")
	if err != nil {
		return "", fmt.Errorf("resolve git exec-path: %w", err)
	}
	name := "git-http-backend"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidate := filepath.Join(strings.TrimSpace(out), name)
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("git-http-backend not found at %s", candidate)
	}
	return candidate, nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
