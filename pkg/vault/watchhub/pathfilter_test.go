package watchhub

import (
	"path/filepath"
	"testing"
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
		got := isNoisyInternalPath(tc.path)
		if got != tc.want {
			t.Fatalf("isNoisyInternalPath(%q) = %v, want %v", tc.path, got, tc.want)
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
		got := shouldDropVaultRelPath(tc.path)
		if got != tc.want {
			t.Fatalf("shouldDropVaultRelPath(%q) = %v, want %v", tc.path, got, tc.want)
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
