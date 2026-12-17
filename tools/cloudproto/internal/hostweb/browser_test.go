//go:build cloudproto_docker

package hostweb

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type playwrightBridge struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
}

func locatePlaywrightModule() string {
	var candidates []string
	if override := os.Getenv("PLAYWRIGHT_NODE_MODULE"); override != "" {
		candidates = append(candidates, override)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err == nil {
		candidates = append(candidates,
			filepath.Join(repoRoot, "web", "node_modules", "playwright"),
			filepath.Join(repoRoot, "web", "node_modules", "playwright-core"),
		)
		out, gitErr := exec.Command("git", "-C", repoRoot, "rev-parse", "--git-common-dir").Output()
		if gitErr == nil {
			commonDir := strings.TrimSpace(string(out))
			if commonDir != "" {
				if !filepath.IsAbs(commonDir) {
					commonDir = filepath.Join(repoRoot, commonDir)
				}
				commonRoot := filepath.Dir(filepath.Clean(commonDir))
				candidates = append(candidates,
					filepath.Join(commonRoot, "web", "node_modules", "playwright"),
					filepath.Join(commonRoot, "web", "node_modules", "playwright-core"),
				)
			}
		}
	}
	for _, cand := range candidates {
		if info, err := os.Stat(filepath.Join(cand, "package.json")); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func startPlaywrightBridge(t *testing.T) *playwrightBridge {
	t.Helper()
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node executable not available")
	}
	pwPath := locatePlaywrightModule()
	if pwPath == "" {
		t.Skip("local Playwright module not available")
	}
	driverPath, err := filepath.Abs("playwright_driver.mjs")
	if err != nil {
		t.Fatalf("resolve playwright_driver.mjs: %v", err)
	}

	b := &playwrightBridge{}
	b.cmd = exec.Command(nodePath, driverPath, pwPath)
	b.cmd.Stderr = &b.stderr
	b.stdin, err = b.cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdoutPipe, err := b.cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	b.stdout = bufio.NewReader(stdoutPipe)
	if err := b.cmd.Start(); err != nil {
		t.Fatalf("start playwright driver: %v", err)
	}
	readyLine, err := b.stdout.ReadString('\n')
	if err != nil {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
		t.Fatalf("playwright driver failed to start: %v (stderr: %s)", err, b.stderr.String())
	}
	var ready map[string]any
	if err := json.Unmarshal([]byte(readyLine), &ready); err != nil || ready["ready"] != true {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
		t.Fatalf("unexpected playwright ready message: %q", readyLine)
	}
	t.Cleanup(func() { b.close() })
	return b
}

func (b *playwrightBridge) call(t *testing.T, op string, args map[string]any) map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()

	req := map[string]any{"op": op}
	for k, v := range args {
		req[k] = v
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal playwright op %q: %v", op, err)
	}
	if _, err := b.stdin.Write(append(encoded, '\n')); err != nil {
		t.Fatalf("write playwright op %q: %v", op, err)
	}
	line, err := b.stdout.ReadString('\n')
	if err != nil {
		t.Fatalf("playwright driver exited on %q: %v (stderr: %s)", op, err, b.stderr.String())
	}
	var resp struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
		Error  string         `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("decode playwright reply for %q: %v (%q)", op, err, line)
	}
	if !resp.OK {
		t.Fatalf("playwright op %q failed:\n%s", op, resp.Error)
	}
	return resp.Result
}

func (b *playwrightBridge) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd == nil || b.cmd.Process == nil {
		return
	}
	_, _ = b.stdin.Write([]byte(`{"op":"quit"}` + "\n"))
	_ = b.stdin.Close()
	done := make(chan struct{})
	go func() {
		_ = b.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = b.cmd.Process.Kill()
		<-done
	}
	b.cmd = nil
}

func newBrowserPage(t *testing.T, pw *playwrightBridge, srv *Server, token string) string {
	t.Helper()
	args := map[string]any{}
	if token != "" {
		args["cookie"] = map[string]any{
			"name":     SessionCookieName,
			"value":    token,
			"url":      srv.URL,
			"httpOnly": true,
			"sameSite": "Strict",
		}
	}
	pid := pw.call(t, "new_page", args)["id"].(string)
	t.Cleanup(func() {
		pw.call(t, "close_page", map[string]any{"id": pid})
	})
	return pid
}

func TestHostedWebBrowserMatrix(t *testing.T) {
	pw := startPlaywrightBridge(t)

	t.Run("search_open_inert_markdown_readonly_ui_and_httponly_cookie", func(t *testing.T) {
		backend := newFakeBackend()
		backend.putNote("stable-xss", "security.md", []byte(
			"# Security Probe\n\n"+
				"<script>window.__rzm_xss = 'script';</script>\n"+
				"<img src=\"http://127.0.0.1:1/leak.png\" onerror=\"window.__rzm_xss='img'\">\n"+
				"<svg onload=\"window.__rzm_xss='svg'\"></svg>\n\n"+
				"[Click trap](javascript:window.__rzm_xss='js')\n"+
				"![Remote tracker](https://example.invalid/pixel.png)\n\n"+
				"- [ ] Unchecked task item\n"+
				"- [x] Checked task item\n",
		))
		srv := newTestServer(t, backend, map[string]string{"tok-alice-browser": "alice"}, nil, Config{PollInterval: 50 * time.Millisecond})

		pid := newBrowserPage(t, pw, srv, "tok-alice-browser")
		nav := pw.call(t, "goto", map[string]any{"id": pid, "url": srv.URL + "/"})
		if nav["status"] != float64(200) {
			t.Fatalf("goto status = %v, want 200", nav["status"])
		}
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-access-state", "expected": "authorized"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "open"})

		authCheck := pw.call(t, "eval", map[string]any{
			"id":   pid,
			"expr": `({ cookie: document.cookie, search: location.search, badge: document.querySelector('[data-testid="readonly-badge"]').textContent })`,
		})["value"].(map[string]any)
		if authCheck["cookie"] != "" || authCheck["search"] != "" || authCheck["badge"] != "Read-only" {
			t.Fatalf("unexpected authCheck: %v", authCheck)
		}

		pw.call(t, "fill_role", map[string]any{"id": pid, "role": "searchbox", "name": "Search published notes", "value": "Security"})
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Search"})
		pw.call(t, "wait_count", map[string]any{"id": pid, "selector": `[data-testid="search-result"]`, "count": 1})

		xssHandle := backend.handleFor("stable-xss", 0)
		pw.call(t, "click", map[string]any{"id": pid, "selector": fmt.Sprintf(`[data-testid="search-result"][data-handle="%s"]`, xssHandle)})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="note-viewer"]`, "attr": "data-note-state", "expected": "loaded"})

		domAudit := pw.call(t, "eval", map[string]any{
			"id": pid,
			"expr": `(() => {
				const note = document.querySelector('[data-testid="note-content"]');
				const buttons = Array.from(document.querySelectorAll('button')).map((b) => b.textContent.trim());
				return {
					xssGlobal: window.__rzm_xss === undefined,
					activeTagsInNote: note.querySelectorAll('script, img, svg, iframe, object, embed, a[href], input, textarea, button, form').length,
					forbiddenControls: document.querySelectorAll('textarea, [contenteditable], input[type="checkbox"], select, iframe').length,
					forbiddenButtonNames: buttons.filter((t) => /edit|save|delete|task|action|assistant|chat|model|run|shell|exec/i.test(t)),
					noteText: note.textContent,
				};
			})()`,
		})["value"].(map[string]any)
		if domAudit["xssGlobal"] != true {
			t.Fatalf("XSS executed: %v", domAudit)
		}
		if domAudit["activeTagsInNote"] != float64(0) || domAudit["forbiddenControls"] != float64(0) {
			t.Fatalf("active tags or forbidden controls found: %v", domAudit)
		}
		if len(domAudit["forbiddenButtonNames"].([]any)) != 0 {
			t.Fatalf("forbidden buttons found: %v", domAudit["forbiddenButtonNames"])
		}
		noteText := domAudit["noteText"].(string)
		for _, want := range []string{
			"Security Probe",
			"<script>window.__rzm_xss = 'script';</script>",
			"[image: Remote tracker]",
			"[ ]Unchecked task item",
		} {
			if !strings.Contains(noteText, want) {
				t.Fatalf("noteText missing %q:\n%s", want, noteText)
			}
		}

		tel := pw.call(t, "telemetry", map[string]any{"id": pid})
		if len(tel["pageErrors"].([]any)) != 0 || len(tel["consoleErrors"].([]any)) != 0 {
			t.Fatalf("browser errors: page=%v console=%v", tel["pageErrors"], tel["consoleErrors"])
		}
		for _, rawReq := range tel["requests"].([]any) {
			req := rawReq.(map[string]any)
			reqURL := req["url"].(string)
			if !strings.HasPrefix(reqURL, srv.URL) {
				t.Fatalf("unexpected external request: %v", req)
			}
			if req["resourceType"] == "image" {
				t.Fatalf("unexpected image fetch: %v", req)
			}
		}

		probes := pw.call(t, "eval", map[string]any{
			"id": pid,
			"expr": `(async () => {
				const edit = await fetch('/api/v1/edits', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'}, body: '{}' });
				const forged = await fetch('/search', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({ generation: 1, query: 'Security', write: true }) });
				const tool = await fetch('/assistant/call', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({ tool: 'shell', arguments: { command: 'id' } }) });
				return { edit: edit.status, forged: forged.status, tool: tool.status };
			})()`,
		})["value"].(map[string]any)
		wantProbes := map[string]any{"edit": float64(404), "forged": float64(403), "tool": float64(403)}
		if !reflect.DeepEqual(probes, wantProbes) {
			t.Fatalf("browser forgery probes = %v, want %v", probes, wantProbes)
		}
	})

	t.Run("search_conflict_before_event_refetches_open_note", func(t *testing.T) {
		backend := newFakeBackend()
		backend.suppressChanged = true
		srv := newTestServer(t, backend, map[string]string{"tok-alice-browser": "alice"}, nil, Config{PollInterval: 50 * time.Millisecond})

		pid := newBrowserPage(t, pw, srv, "tok-alice-browser")
		pw.call(t, "goto", map[string]any{"id": pid, "url": srv.URL + "/"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "open"})
		pw.call(t, "fill_role", map[string]any{"id": pid, "role": "searchbox", "name": "Search published notes", "value": "Alpha"})
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Search"})
		pw.call(t, "click", map[string]any{"id": pid, "selector": `[data-testid="search-result"]`})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "First published note."})

		backend.putNote("stable-alpha", "alpha.md", []byte("# Alpha new edition"))
		backend.advance("", false, "")
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Search"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "new edition"})
	})

	t.Run("sse_refresh_preserves_selected_note_across_edit_rename_stale_and_removal", func(t *testing.T) {
		backend := newFakeBackend()
		srv := newTestServer(t, backend, map[string]string{"tok-alice-browser": "alice"}, nil, Config{PollInterval: 50 * time.Millisecond})

		pid := newBrowserPage(t, pw, srv, "tok-alice-browser")
		pw.call(t, "goto", map[string]any{"id": pid, "url": srv.URL + "/"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "open"})

		pw.call(t, "fill_role", map[string]any{"id": pid, "role": "searchbox", "name": "Search published notes", "value": "Alpha"})
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Search"})
		pw.call(t, "wait_count", map[string]any{"id": pid, "selector": `[data-testid="search-result"]`, "count": 1})

		stableAlpha := backend.stableHandleFor("stable-alpha")
		pw.call(t, "click", map[string]any{"id": pid, "selector": fmt.Sprintf(`[data-testid="search-result"][data-stable-handle="%s"]`, stableAlpha)})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "First published note."})

		backend.clearCalls()
		backend.putNote("stable-alpha", "alpha.md", []byte("# Alpha v2\n\nLive edited body in gen 2.\n"))
		backend.advance("rev-0002", false, "")

		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-generation", "expected": "2"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "Live edited body in gen 2."})
		assertReadCall(t, backend, "alice", 2, stableAlpha)

		backend.putNote("stable-alpha", "gamma-renamed.md", []byte("# Gamma Renamed v3\n\nPreserved after rename.\n"))
		backend.advance("rev-0003", false, "")

		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-generation", "expected": "3"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "Preserved after rename."})
		pw.call(t, "wait_count", map[string]any{"id": pid, "selector": `[data-testid="search-result"]`, "count": 0})
		assertReadCall(t, backend, "alice", 3, stableAlpha)

		backend.setStale(true, "projection build failed")
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stale", "expected": "true"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="stale-banner"]`, "needle": "projection build failed"})
		stillVisible := pw.call(t, "eval", map[string]any{
			"id":   pid,
			"expr": `document.querySelector('[data-testid="note-content"]').textContent`,
		})["value"].(string)
		if !strings.Contains(stillVisible, "Preserved after rename.") {
			t.Fatalf("stale banner hid open note: %q", stillVisible)
		}

		backend.deleteNote("stable-alpha")
		backend.advance("rev-0004", false, "")

		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-generation", "expected": "4"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="note-viewer"]`, "attr": "data-note-state", "expected": "removed"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-removed"]`, "needle": "removed in generation 4"})
		clearedBody := pw.call(t, "eval", map[string]any{
			"id":   pid,
			"expr": `document.querySelector('[data-testid="note-content"]').textContent`,
		})["value"].(string)
		if clearedBody != "" {
			t.Fatalf("removed note left stale DOM body: %q", clearedBody)
		}
	})

	t.Run("sse_reconnect_refetches_after_missed_generation_and_stale_retry", func(t *testing.T) {
		backend := newFakeBackend()
		srv := newTestServer(t, backend, map[string]string{"tok-alice-browser": "alice"}, nil, Config{PollInterval: 50 * time.Millisecond})

		pid := newBrowserPage(t, pw, srv, "tok-alice-browser")
		pw.call(t, "goto", map[string]any{"id": pid, "url": srv.URL + "/"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "open"})

		pw.call(t, "fill_role", map[string]any{"id": pid, "role": "searchbox", "name": "Search published notes", "value": "Beta"})
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Search"})
		pw.call(t, "wait_count", map[string]any{"id": pid, "selector": `[data-testid="search-result"]`, "count": 1})
		stableBeta := backend.stableHandleFor("stable-beta")
		pw.call(t, "click", map[string]any{"id": pid, "selector": fmt.Sprintf(`[data-testid="search-result"][data-stable-handle="%s"]`, stableBeta)})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "Second published note."})

		pw.call(t, "block_route", map[string]any{"id": pid, "pattern": "**/events"})
		pw.call(t, "block_route", map[string]any{"id": pid, "pattern": "**/status"})
		backend.mu.Lock()
		backend.forceStaleStatus = 1
		backend.mu.Unlock()

		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "reconnecting"})

		backend.putNote("stable-beta", "beta.md", []byte("# Beta v3\n\nRecovered after reconnect.\n"))
		backend.advance("rev-0002", false, "")
		backend.advance("rev-0003", false, "")

		pw.call(t, "unblock_route", map[string]any{"id": pid, "pattern": "**/status"})
		pw.call(t, "unblock_route", map[string]any{"id": pid, "pattern": "**/events"})

		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "open"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-generation", "expected": "3"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "Recovered after reconnect."})

		backend.mu.Lock()
		backend.forceStaleNextRead = 1
		backend.mu.Unlock()
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Refresh"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="note-viewer"]`, "attr": "data-note-state", "expected": "loaded"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "Recovered after reconnect."})

		backend.mu.Lock()
		backend.forceStaleNextRead = 5
		backend.mu.Unlock()
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Refresh"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="note-viewer"]`, "attr": "data-note-state", "expected": "stale"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-stale"]`, "needle": "stale"})
		backend.mu.Lock()
		backend.forceStaleNextRead = 0
		backend.mu.Unlock()
		pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Refresh"})
		pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="note-viewer"]`, "attr": "data-note-state", "expected": "loaded"})
		pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "Recovered after reconnect."})
	})

	t.Run("revocation_clears_revoked_browser_without_disrupting_authorized_peer_and_unauth", func(t *testing.T) {
		backend := newFakeBackend()
		srv := newTestServer(t, backend, map[string]string{
			"tok-alice-browser": "alice",
			"tok-bob-browser":   "bob",
		}, nil, Config{PollInterval: 50 * time.Millisecond})

		pidUnauth := newBrowserPage(t, pw, srv, "")
		pw.call(t, "goto", map[string]any{"id": pidUnauth, "url": srv.URL + "/"})
		pw.call(t, "wait_attr", map[string]any{"id": pidUnauth, "selector": `[data-testid="hosted-app"]`, "attr": "data-access-state", "expected": "unauthenticated"})
		pw.call(t, "wait_text", map[string]any{"id": pidUnauth, "selector": `[data-testid="access-denied"]`, "needle": "rzm_session"})

		pidAlice := newBrowserPage(t, pw, srv, "tok-alice-browser")
		pidBob := newBrowserPage(t, pw, srv, "tok-bob-browser")
		stableAlpha := backend.stableHandleFor("stable-alpha")
		for _, pid := range []string{pidAlice, pidBob} {
			pw.call(t, "goto", map[string]any{"id": pid, "url": srv.URL + "/"})
			pw.call(t, "wait_attr", map[string]any{"id": pid, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "open"})
			pw.call(t, "fill_role", map[string]any{"id": pid, "role": "searchbox", "name": "Search published notes", "value": "Alpha"})
			pw.call(t, "click_role", map[string]any{"id": pid, "role": "button", "name": "Search"})
			pw.call(t, "wait_count", map[string]any{"id": pid, "selector": `[data-testid="search-result"]`, "count": 1})
			pw.call(t, "click", map[string]any{"id": pid, "selector": fmt.Sprintf(`[data-testid="search-result"][data-stable-handle="%s"]`, stableAlpha)})
			pw.call(t, "wait_text", map[string]any{"id": pid, "selector": `[data-testid="note-content"]`, "needle": "First published note."})
		}

		backend.revoke("bob")
		backend.putNote("stable-alpha", "alpha.md", []byte("# Alpha v2\n\nVisible to alice only.\n"))
		backend.advance("rev-0002", false, "")

		pw.call(t, "wait_attr", map[string]any{"id": pidBob, "selector": `[data-testid="hosted-app"]`, "attr": "data-access-state", "expected": "forbidden"})
		pw.call(t, "wait_attr", map[string]any{"id": pidBob, "selector": `[data-testid="hosted-app"]`, "attr": "data-stream-state", "expected": "closed"})
		pw.call(t, "wait_text", map[string]any{"id": pidBob, "selector": `[data-testid="access-denied"]`, "needle": "Access denied"})
		bobDOM := pw.call(t, "eval", map[string]any{
			"id": pidBob,
			"expr": `({
				results: document.querySelectorAll('[data-testid="search-result"]').length,
				noteText: document.querySelector('[data-testid="note-content"]').textContent,
				inputDisabled: document.querySelector('[data-testid="search-input"]').disabled,
				generation: document.querySelector('[data-testid="hosted-app"]').dataset.generation,
			})`,
		})["value"].(map[string]any)
		if bobDOM["results"] != float64(0) || bobDOM["noteText"] != "" || bobDOM["inputDisabled"] != true || bobDOM["generation"] != "" {
			t.Fatalf("revoked bob DOM not cleared: %v", bobDOM)
		}

		pw.call(t, "wait_attr", map[string]any{"id": pidAlice, "selector": `[data-testid="hosted-app"]`, "attr": "data-generation", "expected": "2"})
		pw.call(t, "wait_text", map[string]any{"id": pidAlice, "selector": `[data-testid="note-content"]`, "needle": "Visible to alice only."})
	})
}

func assertReadCall(t *testing.T, backend *fakeBackend, subject string, gen int64, handle string) {
	t.Helper()
	want := backendCall{op: "read", subject: subject, generation: gen, arg: handle}
	for _, c := range backend.snapshotCalls() {
		if c == want {
			return
		}
	}
	t.Fatalf("expected backend call %#v, got %#v", want, backend.snapshotCalls())
}

func (b *fakeBackend) handleFor(name string, gen int64) string {
	b.mu.Lock()
	if gen == 0 {
		gen = b.generation
	}
	b.mu.Unlock()
	sid := b.stableID(name)
	oid := hex32(fmt.Sprintf("open:%d:%s", gen, sid))
	return fmt.Sprintf("n_%s_%s", oid, sid)
}
