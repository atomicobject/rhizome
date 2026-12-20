//go:build starter_scripts

// The starter Node suites take about a minute, so they run under their own
// tag: go test -tags "fts5 starter_scripts" ./pkg/app/cli/init
package init

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAoKbScripts(t *testing.T) {
	t.Parallel()
	runScriptTests(t, starterNode(t, 22), "testdata/ao-kb", []string{"--experimental-strip-types"},
		"templates/starters/ao-kb",
		"../../../../testdata/ao-kb-legacy",
		"../../../../testdata/ao-kb-product/account",
		"../../../../testdata/ao-kb-model/account",
		"../../../../testdata/ao-kb-model/intermediate.json",
	)
}

func TestKbScripts(t *testing.T) {
	t.Parallel()
	runScriptTests(t, starterNode(t, 22), "testdata/kb", []string{"--experimental-strip-types"},
		"testdata/ao-kb/locator-parity", "templates/starters/kb")
}

func TestCompoundingScripts(t *testing.T) {
	t.Parallel()
	runScriptTests(t, starterNode(t, 20), "testdata/compounding", nil, "templates/starters/compounding")
}

func TestAgenticEngineeringDeliveryLibrary(t *testing.T) {
	t.Parallel()
	node, err := findNode(22)
	require.NoError(t, err)
	runScriptTests(t, node, "testdata/agentic-engineering", []string{"--experimental-strip-types"},
		"templates/starters/agentic-engineering/module/views/delivery/lib",
		"templates/starters/agentic-engineering/module/scripts",
	)
}

func TestAgenticEngineeringWriteActions(t *testing.T) {
	t.Parallel()
	node, err := findNode(22)
	require.NoError(t, err)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("write action tests need git")
	}
	runScriptTests(t, node, "testdata/agentic-engineering/writes", nil,
		"templates/starters/agentic-engineering/module/scripts",
		"templates/starters/agentic-engineering/repo/docs/efforts/templates",
		"../../../../testdata/agentic-engineering/mixed",
	)
}

func runScriptTests(t *testing.T, node, testDir string, flags []string, inputs ...string) {
	t.Helper()
	// Go caches test results by the files a test reads; Node reads these, so
	// read them here too or an edited script would reuse a cached pass.
	for _, dir := range append(inputs, testDir) {
		require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			_, err = os.ReadFile(path)
			return err
		}))
	}

	// node --test does not search a directory argument, so list the files.
	tests, err := filepath.Glob(filepath.Join(testDir, "*.test.mjs"))
	require.NoError(t, err)
	require.NotEmpty(t, tests)
	args := append(flags, "--test")
	out, err := exec.Command(node, append(args, tests...)...).CombinedOutput()
	require.NoError(t, err, "node --test failed:\n%s", out)
}
