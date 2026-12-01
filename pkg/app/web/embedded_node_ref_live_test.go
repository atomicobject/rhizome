package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Embedded nodes listed by a typed root must open by the ref that root
// returned, through the live runtime and HTTP GraphQL that `rzm serve` runs.
// The YAML record source is admitted by a config change after startup, and
// the Markdown entries are embedded headings addressed by slug and offset.
func TestLiveRuntimePublicNodeOpensEmbeddedRefs(t *testing.T) {
	root := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(body), 0o644))
	}
	write(".rhizome/ontology/schema.graphql", `
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/services.yaml"], select: "services", key: {field: "id"}, title: ["name", "$key"], space: "selected", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
}
type Registry @node(paths: [".kb/registry.md"]) {
  entries: [Entry!] @contains(level: H3)
}
type Guide @node(paths: ["guides/*.md"]) {
  entries: [Entry!] @contains(level: H3)
}
type Entry implements Section @node(locator: EMBEDDED) {
  summary: String @field
}
`)
	// The vault starts without the YAML include, as AO KB adds its model files
	// to an already running vault.
	write(".rhizome/config.yml", "code:\n  enabled: true\nnotes:\n  includes: [\"**/*.md\", \".kb/registry.md\"]\n")
	write("model/services.yaml", "services:\n  - id: A\n    name: Alpha\n")
	write(".kb/registry.md", "# Registry\n\n### cf-001: first ↔ second\nsummary:: dot folder entry\n")
	write("guides/intro.md", "# Intro\n\n### Getting started\nsummary:: plain folder entry\n")

	live, err := bootstrap.NewLiveRuntime(t.Context(), bootstrap.LiveOptions{VaultName: root, DisableSessionStore: true, ForceFSNotify: true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, live.Close()) })
	ready, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	require.NoError(t, live.WaitForCodeIndex(ready))
	require.True(t, live.WaitForLeader(ready))
	runtime := &Runtime{Live: live}
	runtime.EnableIndexGate()
	runtime.MarkIndexReady()
	server, err := NewServer(t.Context(), Config{
		Vault: live.Vault, VaultDef: live.VaultDef, VaultPath: live.VaultPath,
		Cache: live.Cache(), Runtime: runtime, NoteMetadata: live.NoteMetadataIndexer(), NotePathOwned: live.NotePathOwned,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Close()) })
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)

	graphql := func(query string, variables map[string]any) map[string]any {
		t.Helper()
		body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
		require.NoError(t, err)
		client := &http.Client{Timeout: 10 * time.Second}
		response, err := client.Post(httpServer.URL+"/api/v1/graphql", "application/json", bytes.NewReader(body))
		require.NoError(t, err)
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, response.StatusCode, string(raw))
		var payload struct {
			Data   map[string]any
			Errors any
		}
		require.NoError(t, json.Unmarshal(raw, &payload))
		require.Nil(t, payload.Errors, string(raw))
		return payload.Data
	}
	listedRefs := func() map[string]map[string]any {
		data := graphql(`{ service { title ref { ref notePath fragment structural } } entry { title ref { ref notePath fragment structural } } }`, nil)
		refs := map[string]map[string]any{}
		for _, root := range []string{"service", "entry"} {
			rows, _ := data[root].([]any)
			for _, row := range rows {
				fields := row.(map[string]any)
				refs[fields["title"].(string)] = fields["ref"].(map[string]any)
			}
		}
		return refs
	}
	require.Eventually(t, func() bool {
		return live.LiveHealth().LastCompletedEpoch != nil && live.Lane() != nil && !live.Lane().Status().Busy
	}, 15*time.Second, 20*time.Millisecond, "initial live resync did not finish: %+v", live.LiveHealth())
	write(".rhizome/config.yml", "code:\n  enabled: true\nnotes:\n  includes: [\"**/*.md\", \".kb/registry.md\", \"model/services.yaml\"]\n")
	refs := listedRefs()
	for deadline := time.Now().Add(15 * time.Second); refs["Alpha"] == nil && time.Now().Before(deadline); refs = listedRefs() {
		time.Sleep(50 * time.Millisecond)
	}
	resolve := func(ref string) map[string]any {
		t.Helper()
		node, _ := graphql(`query($ref: String!) { node(ref: $ref) { __typename title } }`, map[string]any{"ref": ref})["node"].(map[string]any)
		assert.NotNil(t, node, "node(ref: %q) did not resolve", ref)
		return node
	}
	for title, typeName := range map[string]string{"Alpha": "Service", "cf-001: first ↔ second": "Entry", "Getting started": "Entry"} {
		listed := refs[title]
		require.NotNil(t, listed, "typed root did not list %q: %v", title, refs)
		// The desktop app opens the host file's pane first, then the node by
		// its canonical ref, or by its structural ref for a heading
		// (web/src/api/client.ts publicWorkspaceRef).
		notePath := listed["notePath"].(string)
		resolve(notePath)
		requested := []string{listed["ref"].(string)}
		if fragment := listed["fragment"].(string); !strings.HasPrefix(fragment, "record:") {
			requested = append(requested, notePath+"#struct:"+listed["structural"].(string))
		}
		for _, ref := range requested {
			if node := resolve(ref); node != nil {
				assert.Equal(t, typeName, node["__typename"], ref)
				assert.Equal(t, title, node["title"], ref)
			}
		}
	}
}
