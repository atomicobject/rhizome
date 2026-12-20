package init

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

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

func TestStarterTemplatesShipNoScriptTests(t *testing.T) {
	t.Parallel()
	require.NoError(t, fs.WalkDir(agentHelperTemplates, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		require.NotContains(t, path, "testdata", "test fixtures belong under pkg/app/cli/init/testdata")
		require.False(t, strings.HasSuffix(path, ".test.mjs"), "%s would be installed downstream", path)
		return nil
	}))
}
