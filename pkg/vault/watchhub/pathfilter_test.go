package watchhub

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsNoisyInternalPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{path: "/repo/.gocache/ab/cd", want: true},
		{path: "/repo/.gotmp/go-build123", want: true},
		{path: "/repo/worktrees/feature/.gocache/xx", want: true},
		{path: "/repo/.rhizome/db.sqlite-wal", want: false},
		{path: "/repo/pkg/service/main.go", want: false},
		{path: "", want: false},
	}
	for _, tc := range cases {
		got := shouldDropBackendPath(tc.path)
		if got != tc.want {
			t.Fatalf("shouldDropBackendPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestShouldDropBackendPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{path: "/repo/.rhizome/db.sqlite", want: false},
		{path: "/repo/.rhizome/db.sqlite-wal", want: false},
		{path: "/repo/.rhizome/config.yml", want: false},
		{path: "/repo/.rhizome/ignore", want: false},
		{path: "/repo/.rhizome/ontology/schema.graphql", want: false},
		{path: "/tmp/.rhizome/worktrees/repo/pkg/main.go", want: false},
		{path: "/repo/.claude/worktrees/kind-shaw/web/main.go", want: false},
		{path: "/repo/web/node_modules/playwright-core/index.js", want: false},
		{path: "/repo/pkg/node_modules_helper/main.go", want: false},
		{path: "/repo/notes/project.md", want: false},
	}
	for _, tc := range cases {
		got := shouldDropBackendPath(tc.path)
		if got != tc.want {
			t.Fatalf("shouldDropBackendPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestShouldDropVaultRelPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{path: ".claude/worktrees/kind-shaw/web/main.go", want: true},
		{path: "web/node_modules/playwright-core/index.js", want: true},
		{path: ".git/FETCH_HEAD", want: true},
		{path: ".git/refs/remotes/origin/HEAD.lock", want: true},
		{path: "notes/.gitignore", want: false},
		{path: ".rhizome/db.sqlite", want: true},
		{path: ".rhizome/db.sqlite-wal", want: true},
		{path: ".rhizome/db.sqlite-shm", want: true},
		{path: ".rhizome/db.sqlite.init.lock", want: true},
		{path: ".rhizome/diagnostics/reports/r.json", want: true},
		{path: ".rhizome/runtime.json", want: true},
		{path: ".rhizome/runtime.lock", want: true},
		{path: ".rhizome/runtime-port", want: true},
		{path: ".rhizome/index.lock", want: true},
		{path: ".rhizome/index.priority", want: true},
		{path: ".rhizome/cache/agentic-engineering/state.json", want: true},
		{path: ".rhizome/ontology", want: false},
		{path: ".rhizome/ontology/schema.graphql.tmp", want: true},
		{path: ".rhizome/modules", want: false},
		{path: ".rhizome/modules/compounding", want: false},
		{path: ".rhizome/modules/compounding/ontology", want: false},
		{path: ".rhizome/modules/compounding/ontology/compounding.graphql", want: false},
		{path: ".rhizome/modules/compounding/views", want: false},
		{path: ".rhizome/modules/compounding/scripts/mine.mjs", want: false},
		{path: ".rhizome/modules/ao-kb/bindings/refresh.lock", want: true},
		{path: ".rhizome/modules/ao-kb/bindings/index-receipt.json", want: true},
		{path: ".rhizome/modules/ao-kb/bindings/state.tmp", want: true},
		{path: ".rhizome/modules/ao-kb/bindings/state.previous", want: true},
		{path: ".rhizome/modules/ao-kb/bindings/refresh.1234.tmp/owner.json", want: true},
		{path: ".rhizome/modules/ao-kb/bindings/refresh.lock/owner.json", want: true},
		{path: ".rhizome/modules/ao-kb/bindings/refresh.previous/owner.json", want: true},
		{path: ".rhizome/modules/Bad_Name", want: false},
		{path: ".rhizome/config.yml", want: false},
		{path: ".rhizome/ignore", want: false},
		{path: ".rhizome/source-ownership.yml", want: false},
		{path: ".rhizome/ontology/schema.graphql", want: false},
		{path: ".rhizome/modules/team/ontology/team.graphql", want: false},
		{path: ".rhizome/query-recipes", want: false},
		{path: ".rhizome/query-recipes/spec-driven.yaml", want: false},
		{path: ".rhizome/query-recipes/guide.md", want: false},
		{path: ".rhizome/modules/team/recipes", want: false},
		{path: ".rhizome/modules/team/recipes/roster.yaml", want: false},
		{path: ".rhizome/modules/team/recipes/guide.md", want: false},
		{path: ".rhizome/modules/team/recipes/guide.markdown", want: false},
		{path: ".rhizome/tasks", want: false},
		{path: ".rhizome/tasks/daily.yaml", want: false},
		{path: ".rhizome/modules/team/tasks/weekly.yaml", want: false},
		{path: ".rhizome/modules/team/actions", want: false},
		{path: ".rhizome/modules/team/actions/check.yaml", want: false},
		{path: ".rhizome/workflows.yml", want: false},
		{path: ".rhizome/views/board.tsx", want: false},
		{path: ".rhizome/modules/team/views/board.tsx", want: false},
		{path: "pkg/node_modules_helper/main.go", want: false},
		{path: "../.claude/worktrees/repo/pkg/main.go", want: true},
		{path: "notes/project.md", want: false},
	}
	for _, tc := range cases {
		got := ShouldDropVaultRelPath(tc.path)
		if got != tc.want {
			t.Fatalf("ShouldDropVaultRelPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

// The index database lives in the vault's .rhizome folder. Its writes must not
// reach the backend buffer, or a large index run overflows it and forces a
// full resync; config, ignore rules, ontology schemas, and a vault that itself
// sits under some other .rhizome folder must still get through.
func TestHubDropsGeneratedRhizomeStateAtIngress(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, ".rhizome", "worktrees", "repo")
	hub, err := NewHub(root, Options{DisableFSNotify: true})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		".rhizome/db.sqlite":                      true,
		".rhizome/db.sqlite-wal":                  true,
		".rhizome/user-state.sqlite-shm":          true,
		".rhizome/diagnostics/runtime-output.log": true,
		".rhizome/config.yml":                     false,
		".rhizome/ignore":                         false,
		".rhizome/ontology/schema.graphql":        false,
		".rhizome/ontology":                       false,
		".rhizome/modules":                        false,
		".rhizome/modules/team":                   false,
		".rhizome/modules/team/ontology":          false,
		".rhizome/modules/team/recipes/guide.md":  false,
		".rhizome/modules/team/scripts/run.mjs":   false,
		".rhizome/runtime.lock":                   true,
		".rhizome/index.lock":                     true,
		"pkg/main.go":                             false,
		"notes/project.md":                        false,
	}
	for rel, want := range cases {
		if got := hub.dropsAtIngress(filepath.Join(root, filepath.FromSlash(rel))); got != want {
			t.Errorf("dropsAtIngress(%q) = %v, want %v", rel, got, want)
		}
	}
	if hub.dropsAtIngress(filepath.Join(parent, "elsewhere", "note.md")) {
		t.Error("a path outside the vault must reach the hub")
	}
}

func TestIsRecipeFile(t *testing.T) {
	cases := map[string]bool{
		".rhizome/query-recipes/spec.yaml":             true,
		".rhizome/query-recipes/spec.yml":              true,
		".rhizome/query-recipes/spec.md":               true,
		".rhizome/modules/team/recipes/guide.md":       true,
		".rhizome/modules/team/recipes/guide.markdown": true,
		".rhizome/modules/team/recipes/GUIDE.MD":       true,
		".rhizome/modules/team/recipes/cache.json":     false,
		".rhizome/modules/team/recipes/run.mjs":        false,
	}
	for path, want := range cases {
		if got := IsRecipeFile(path); got != want {
			t.Errorf("IsRecipeFile(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestHubDropsConfiguredVaultLocalIndexPathsAtIngress(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "vault")
	if err := os.MkdirAll(filepath.Join(root, "indexes"), 0o755); err != nil {
		t.Fatal(err)
	}
	hub, err := NewHub(root, Options{
		DisableFSNotify: true,
		IndexPaths: []string{
			filepath.Join(root, "indexes", "shared.sqlite"),
			"shared.sqlite",
			filepath.Join(parent, "external.sqlite"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hub.Close() })

	cases := map[string]bool{
		"indexes/shared.sqlite":           true,
		"indexes/shared.sqlite-wal":       true,
		"indexes/shared.sqlite-shm":       true,
		"indexes/shared.sqlite-journal":   true,
		"indexes/shared.sqlite.init.lock": true,
		"shared.sqlite":                   true,
		"shared.sqlite-wal":               true,
		"shared.sqlite-shm":               true,
		"shared.sqlite-journal":           true,
		"shared.sqlite.init.lock":         true,
		"indexes/other.sqlite":            false,
		"indexes/readme.md":               false,
		"notes/project.md":                false,
	}
	for rel, want := range cases {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if got := hub.dropsAtIngress(abs); got != want {
			t.Errorf("dropsAtIngress(%q) = %v, want %v", rel, got, want)
		}
		if got := hub.ShouldDropVaultRelPath(rel); got != want {
			t.Errorf("ShouldDropVaultRelPath(%q) = %v, want %v", rel, got, want)
		}
	}

	// Verify dynamic SetIndexPaths updates exclusions cleanly.
	hub.SetIndexPaths([]string{"data/alt.sqlite"})
	if !hub.ShouldDropVaultRelPath("data/alt.sqlite-wal") {
		t.Error("expected updated indexPath sidecar to be dropped")
	}
	if hub.ShouldDropVaultRelPath("indexes/shared.sqlite-wal") {
		t.Error("expected replaced indexPath sidecar to no longer be dropped")
	}
}

func TestWatchHubFSNotifyDropsVaultLocalIndexPathWrites(t *testing.T) {
	if os.Getenv("RZM_SKIP_FILESYSTEM_WATCH_TESTS") == "1" {
		t.Skip("filesystem watcher tests explicitly disabled")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "indexes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}

	hub, err := NewHub(root, Options{
		ForceFSNotify: true,
		Debounce:      5 * time.Millisecond,
		IndexPaths: []string{
			filepath.Join(root, "indexes", "shared.sqlite"),
			"shared.sqlite",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hub.Start(ctx)
	t.Cleanup(func() { _ = hub.Close() })

	if err := hub.AddRoot(root, RootOptions{Kind: RootNotes, WatchForIgnore: true}); err != nil {
		t.Fatal(err)
	}
	hub.AddWatchRoots()
	waitForBackendReady(t, hub, 5*time.Second)

	eventsCh := make(chan WatchEvent, 64)
	unsub := hub.Subscribe("all", Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true}, func(_ context.Context, batch []WatchEvent) {
		for _, ev := range batch {
			eventsCh <- ev
		}
	}, nil)
	defer unsub()

	for _, rel := range []string{
		"indexes/shared.sqlite",
		"indexes/shared.sqlite-wal",
		"indexes/shared.sqlite-shm",
		"indexes/shared.sqlite-journal",
		"indexes/shared.sqlite.init.lock",
		"shared.sqlite",
		"shared.sqlite-wal",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("sqlite-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate Windows ReadDirectoryChangesW emitting OpWrite on the parent
	// directory "indexes" when a dropped SQLite sidecar inside it is written.
	hub.handleBackendEvent(BackendEvent{
		Path:       filepath.Join(root, "indexes"),
		Op:         OpWrite,
		IsDirKnown: false,
	})
	// Control write to prove the watcher is live and receiving events.
	if err := os.WriteFile(filepath.Join(root, "notes", "ok.md"), []byte("# OK\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(5 * time.Second)
	sawControl := false
	for !sawControl {
		select {
		case ev := <-eventsCh:
			if ev.RelPath == "notes/ok.md" {
				sawControl = true
				continue
			}
			t.Fatalf("unexpected event for vault-local index DB or sidecar: %+v", ev)
		case <-deadline:
			t.Fatal("timed out waiting for control note event")
		}
	}
}
