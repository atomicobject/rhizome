package init

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAoKbScripts(t *testing.T) {
	runScriptTests(t, starterNode(t, 22), "testdata/ao-kb", []string{"--experimental-strip-types"},
		"templates/starters/ao-kb",
		"../../../../testdata/ao-kb-legacy",
		"../../../../testdata/ao-kb-product/account",
		"../../../../testdata/ao-kb-model/account",
		"../../../../testdata/ao-kb-model/intermediate.json",
	)
}

func TestKbScripts(t *testing.T) {
	runScriptTests(t, starterNode(t, 22), "testdata/kb", []string{"--experimental-strip-types"},
		"testdata/ao-kb/locator-parity", "templates/starters/kb")
}

func TestCompoundingScripts(t *testing.T) {
	runScriptTests(t, starterNode(t, 20), "testdata/compounding", nil, "templates/starters/compounding")
}

func TestAgenticEngineeringDeliveryLibrary(t *testing.T) {
	node, err := findNode(22)
	require.NoError(t, err)
	runScriptTests(t, node, "testdata/agentic-engineering", []string{"--experimental-strip-types"},
		"templates/starters/agentic-engineering/module/views/delivery/lib",
		"templates/starters/agentic-engineering/module/scripts",
	)
}

func TestAgenticEngineeringWriteActions(t *testing.T) {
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

func findNode(minMajor int) (string, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return "", err
	}
	out, err := exec.Command(node, "--version").Output()
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(out))
	part, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), ".")
	major, err := strconv.Atoi(part)
	if err != nil || major < minMajor {
		return "", fmt.Errorf("need Node %d or later, found %s", minMajor, version)
	}
	return node, nil
}

func starterNode(t *testing.T, minMajor int) string {
	t.Helper()
	node, err := findNode(minMajor)
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	return node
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

func TestStarterTemplatesShipNoScriptTests(t *testing.T) {
	require.NoError(t, fs.WalkDir(agentHelperTemplates, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		require.NotContains(t, path, "testdata", "test fixtures belong under pkg/app/cli/init/testdata")
		require.False(t, strings.HasSuffix(path, ".test.mjs"), "%s would be installed downstream", path)
		return nil
	}))
}
