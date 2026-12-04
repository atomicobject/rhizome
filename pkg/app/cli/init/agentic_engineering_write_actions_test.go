package init

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAgenticEngineeringWriteActions runs the Node tests for the starter's
// write actions (effort-new, effort-close, settle, decision-record) against a
// temporary copy of testdata/agentic-engineering/mixed.
func TestAgenticEngineeringWriteActions(t *testing.T) {
	node, err := exec.LookPath("node")
	require.NoError(t, err, "write action tests require pinned Node")
	require.NoError(t, requireNode22(node))
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("write action tests need git")
	}
	// Read the Node inputs so Go invalidates cached results when they change.
	for _, dir := range []string{
		"testdata/agentic-engineering/writes",
		"templates/starters/agentic-engineering/module/scripts",
		"templates/starters/agentic-engineering/repo/docs/efforts/templates",
		"../../../../testdata/agentic-engineering/mixed",
	} {
		require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			_, err = os.ReadFile(path)
			return err
		}))
	}
	tests, err := filepath.Glob("testdata/agentic-engineering/writes/*.test.mjs")
	require.NoError(t, err)
	require.NotEmpty(t, tests)
	out, err := exec.Command(node, append([]string{"--test"}, tests...)...).CombinedOutput()
	require.NoError(t, err, "write action tests failed:\n%s", out)
}
