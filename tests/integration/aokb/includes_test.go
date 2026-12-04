//go:build integration

package aokb

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// fakeAdapter stands in for `uv run ... adapter.py`: it prints the checked AO intermediate
// that AOKB_INTERMEDIATE names, with its input hashes taken from the vault as AO would. With
// AOKB_ENGINE set, it reads as that unverified kb-site release, at the commit its tag names, and
// appends the package uv was asked for to AOKB_UV_LOG.
const fakeAdapter = `import {createHash} from 'node:crypto';
import {appendFileSync, readFileSync} from 'node:fs';
import path from 'node:path';
const args = process.argv.slice(2);
if (args[0] === '--version') { console.log('uv 0.0.0-fixture'); process.exit(0); }
const root = args[args.indexOf('--root') + 1];
const ir = JSON.parse(readFileSync(process.env.AOKB_INTERMEDIATE, 'utf8'));
for (const input of ir.inputs) {
  try { input.hash = 'sha256:' + createHash('sha256').update(readFileSync(path.join(root, input.path))).digest('hex'); }
  catch (error) { if (error.code !== 'ENOENT') throw error; input.hash = null; }
}
if (process.env.AOKB_ENGINE) {
  appendFileSync(process.env.AOKB_UV_LOG, args.find(arg => arg.includes('packages/kb-site')) + '\n');
  ir.toolkit = {...ir.toolkit, version: process.env.AOKB_ENGINE, revision: '0123456789abcdef0123456789abcdef01234567'};
  ir.diagnostics.push({code: 'ao_engine_unverified', severity: 'warning', message: 'kb-site@' + process.env.AOKB_ENGINE + ' is not a revision Rhizome has verified'});
}
process.stdout.write(JSON.stringify(ir));
`

// A KB indexed with bindings gains a model file that compiles to new hyphenated kinds, then AO
// curation documents. Refresh and the index wrapper append exactly the includes each needs,
// keeping every other line, and the real binary serves the new records by typed root. Before
// this, the new sources were compiled but never indexed, and the index wrapper failed on them.
func TestAOKBRefreshAndIndexIncludeNewSources(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the PATH with a fake uv is built from symlinks and a shell script")
	}
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "synthetic release unavailable", http.StatusForbidden)
	}))
	defer releases.Close()
	t.Setenv("RZM_UPDATE_MANIFEST_URL", releases.URL+"/releases/latest")

	shim, err := exec.LookPath("node")
	require.NoError(t, err, "the AO KB binding compiler needs Node")
	// A version manager's shim may not run from a PATH without the manager, so link the executable.
	out, err := exec.Command(shim, "-p", "process.execPath").Output()
	require.NoError(t, err)
	node := strings.TrimSpace(string(out))
	repo := fixture.RepoRoot(t)
	model := filepath.Join(repo, "testdata/ao-kb-model")
	kb := &aoKB{t: t, root: filepath.Join(t.TempDir(), "vault"), home: t.TempDir()}
	require.NoError(t, os.CopyFS(kb.root, os.DirFS(filepath.Join(model, "account"))))
	kb.write(".rhizome/config.yml", "# Synthetic AO KB vault.\nnotes:\n  # Markdown everywhere; refresh adds the model sources.\n  includes:\n    - '**/*.md'\n  links: wikilinks\n")
	pinned := filepath.Join(kb.root, ".rhizome", "bin", appupdate.CurrentPlatformDir(), "rzm")
	require.NoError(t, os.MkdirAll(filepath.Dir(pinned), 0o755))
	require.NoError(t, os.Symlink(rzmBinary(t), pinned))
	require.NoError(t, appupdate.WriteVersionMarker(pinned, version.Version))
	output, err := kb.rzm("init", "--add-addon", "ao-kb", "--agents", "none")
	require.NoError(t, err, output)

	// PATH holds node, rzm, and a uv that answers with a checked intermediate.
	bin := t.TempDir()
	require.NoError(t, os.Symlink(node, filepath.Join(bin, "node")))
	require.NoError(t, os.Symlink(rzmBinary(t), filepath.Join(bin, "rzm")))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "fake-adapter.mjs"), []byte(fakeAdapter), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "uv"), []byte("#!/bin/sh\nexec node \""+filepath.Join(bin, "fake-adapter.mjs")+"\" \"$@\"\n"), 0o755))
	env := []string{}
	for _, value := range kb.env() {
		if !strings.HasPrefix(value, "PATH=") && !strings.HasPrefix(value, "RZM=") {
			env = append(env, value)
		}
	}
	env = append(env, "PATH="+bin, "XDG_CACHE_HOME="+t.TempDir())
	t.Cleanup(func() { fixture.StopRuntime(t, kb.root) })
	intermediate := filepath.Join(model, "intermediate.json")
	run := func(args ...string) map[string]any {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, filepath.Join(bin, "node"), args...)
		command.Dir, command.Env, command.Stdin = kb.root, append(env, "AOKB_INTERMEDIATE="+intermediate), strings.NewReader("{}")
		out, _ := command.Output()
		var report map[string]any
		require.NoError(t, json.Unmarshal(out, &report), "%s: %s", strings.Join(args, " "), out)
		return report
	}
	const compiler, check = ".rhizome/modules/ao-kb/bindings/cli.mjs", ".rhizome/modules/ao-kb/scripts/check.mjs"
	includes := func() []string {
		t.Helper()
		var config struct {
			Notes struct{ Includes []string }
		}
		require.NoError(t, yaml.Unmarshal([]byte(kb.read(".rhizome/config.yml")), &config))
		return config.Notes.Includes
	}
	row := func(report map[string]any, name string) string {
		t.Helper()
		for _, check := range report["checks"].([]any) {
			if check := check.(map[string]any); check["name"] == name {
				return check["status"].(string)
			}
		}
		t.Fatalf("no %q row in %v", name, report)
		return ""
	}
	added := func(report map[string]any) []string {
		for _, diagnostic := range report["diagnostics"].([]any) {
			if diagnostic := diagnostic.(map[string]any); diagnostic["code"] == "ao_note_includes_added" {
				return []string{diagnostic["message"].(string)}
			}
		}
		return nil
	}

	report := run(compiler, "refresh-bindings", "--product", "alpha")
	require.Equal(t, true, report["bindingsReady"], report)
	want := []string{"**/*.md", "artifacts/_assets/_model/lane.yaml", "products/alpha/artifacts/_assets/_model/lane.yaml", "products/alpha/artifacts/_assets/engine-blocks/rows.json"}
	require.Equal(t, want, includes())
	report = run(compiler, "index")
	require.Equal(t, true, report["indexReady"], report)

	// AO adds record-states.yaml at the account and product roots, and the metamodel kind that reads it.
	overlay := filepath.Join(model, "added")
	require.NoError(t, filepath.WalkDir(overlay, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(overlay, path)
		require.NoError(t, err)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		kb.write(filepath.ToSlash(rel), string(data))
		return nil
	}))
	intermediate = filepath.Join(model, "intermediate-added.json")
	require.Equal(t, "stale", run(compiler, "check")["status"])
	report = run(compiler, "refresh-bindings")
	require.Equal(t, true, report["bindingsReady"], report)
	require.Len(t, added(report), 1, report)
	want = append(want, "artifacts/_assets/_model/record-states.yaml", "products/alpha/artifacts/_assets/_model/record-states.yaml")
	require.Equal(t, want, includes(), "exactly the new sources are appended")
	for _, name := range []string{"AOKBModel_record_2d_state_product", "AOKBModel_record_2d_state_product_list", "AOKBModel_record_2d_state_account", "AOKBModel_record_2d_state_account_list"} {
		require.FileExists(t, filepath.Join(kb.root, ".rhizome/modules/ao-kb/views/knowledge", name+".yaml"))
	}
	report = run(compiler, "index")
	require.Equal(t, true, report["indexReady"], report)
	// The generated views, the interface-mounted one included, and the recipes validate against the compiled schema.
	for _, check := range []string{"views", "query-recipes"} {
		output, err = kb.rzm("validate", check)
		require.NoError(t, err, output)
	}
	output, err = kb.rzm("ontology", "query", "--query", `{
		product: aOKBModel_record_2d_state_product(first: 10) { aoValue title }
		account: aOKBModel_record_2d_state_account(first: 10) { aoValue title }
	}`)
	require.NoError(t, err, output)
	var records struct {
		Data       map[string][]struct{ AoValue, Title string }
		Extensions struct {
			TypedRoots map[string]struct{ Status string }
		}
	}
	require.NoError(t, json.Unmarshal([]byte(output), &records), output)
	titles := map[string]string{}
	for root, rows := range records.Data {
		require.Equal(t, "complete", records.Extensions.TypedRoots[root].Status, root)
		for _, row := range rows {
			titles[root+":"+row.AoValue] = row.Title
		}
	}
	// Beta's account row stays out; rows with no name take their text or statement as the title.
	require.Equal(t, map[string]string{"product:review": "In review", "product:published": "Visible to every reader",
		"account:draft": "Draft", "account:archived": "Kept for audit only"}, titles)
	report = run(check)
	require.Equal(t, "ok", row(report, "note includes"), report)
	require.Equal(t, true, report["indexReady"], report)

	// A curation run writes a new hidden document with no binding change; only the index wrapper runs.
	kb.write(".kb/curation/_lifecycle_log.md", "# Lifecycle log\n\nSynthetic curation run.\n")
	report = run(check)
	require.Equal(t, "warning", row(report, "note includes"))
	require.Equal(t, false, report["knowledgeIndexReady"])
	report = run(compiler, "index")
	require.Equal(t, true, report["indexReady"], report)
	require.Equal(t, true, report["knowledgeIndexReady"], report)
	require.Equal(t, append(want, ".kb/curation/*.md"), includes())
	report = run(check)
	require.Equal(t, "ok", row(report, "note includes"), report)
	require.Equal(t, true, report["knowledgeIndexReady"], report)
	output, err = kb.rzm("ontology", "query", "--query", `{ curationDocument(first: 10) { path } }`)
	require.NoError(t, err, output)
	require.Contains(t, output, ".kb/curation/_lifecycle_log.md")

	// A KB AO scaffolded with a kb-site release Rhizome has not verified refreshes by that release's tag,
	// then indexes and checks offline at the commit the tag named.
	for _, manifest := range []string{".kb/config/manifest.json", "products/alpha/.kb/config/manifest.json"} {
		kb.write(manifest, `{"siteEngine": {"source": "git+ssh://git@github.com/atomicobject/atomic-ai-prompt-toolkit", "version": "3.173.0"}}`)
	}
	uvLog := filepath.Join(t.TempDir(), "uv.log")
	env = append(env, "AOKB_ENGINE=3.173.0", "AOKB_UV_LOG="+uvLog)
	// Until refresh fetches the release, the offline check cannot prepare it and says how to.
	report = run(compiler, "check")
	require.Equal(t, "dependency missing", report["status"], report)
	require.Contains(t, fmt.Sprint(report["diagnostics"]), "kb-site@3.173.0 has not been fetched yet")
	report = run(compiler, "refresh-bindings")
	require.Equal(t, true, report["bindingsReady"], report)
	report = run(compiler, "index")
	require.Equal(t, true, report["indexReady"], report)
	report = run(check)
	require.Equal(t, true, report["indexReady"], report)
	fetched, err := os.ReadFile(uvLog)
	require.NoError(t, err)
	const toolkit = "git+https://github.com/atomicobject/atomic-ai-prompt-toolkit@"
	packages := strings.Fields(string(fetched))
	require.Equal(t, toolkit+"kb-site%403.173.0#subdirectory=packages/kb-site", packages[0], "refresh fetches the release tag")
	require.Subset(t, []string{toolkit + "0123456789abcdef0123456789abcdef01234567#subdirectory=packages/kb-site"}, packages[1:], "offline runs use the commit")

	config := kb.read(".rhizome/config.yml")
	for _, kept := range []string{"# Synthetic AO KB vault.", "# Markdown everywhere; refresh adds the model sources.", "links: wikilinks"} {
		require.Contains(t, config, kept)
	}
}
