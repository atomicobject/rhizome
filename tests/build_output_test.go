//go:build repo_content

package repocontent_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCLIOnlyBuildTargetsReserveWebOutputs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a native POSIX shell")
	}
	root := repositoryRoot(t)
	fixture := t.TempDir()
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(fixture, "Makefile"), makefile, 0o644))
	require.NoError(t, os.Symlink(filepath.Join(root, "scripts"), filepath.Join(fixture, "scripts")))
	require.NoError(t, os.MkdirAll(filepath.Join(fixture, "services", "team-api"), 0o755))
	compiler := `#!/bin/sh
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then
    printf '%s' compiled > "$2"
    exit $?
  fi
  shift
done
exit 2
`
	tools := filepath.Join(fixture, "tools")
	require.NoError(t, os.Mkdir(tools, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tools, "go"), []byte(compiler), 0o755))
	cases := []struct {
		target, output, protected, override string
	}{
		{"build", "bin/linux/rzm-cli", "bin/linux/rzm", "BINARY_NAME=rzm"},
		{"build-release", "bin/linux/rzm-cli", "bin/linux/rzm", "BINARY_NAME=rzm"},
		{"build-stripped", "bin/rzm-cli", "bin/rzm", "BINARY_NAME=rzm"},
		{"dev-build-backend", "bin/linux/rzm-cli", "bin/linux/rzm", "DEV_BINARY=bin/linux/../linux/rzm"},
	}
	run := func(target string, overrides ...string) (string, error) {
		args := []string{target, "NO_WEB=1", "GOOS=linux", "GOARCH=amd64"}
		cmd := exec.Command("make", append(args, overrides...)...)
		cmd.Dir = fixture
		cmd.Env = []string{"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"), "PWD=" + fixture}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			output := filepath.Join(fixture, tc.output)
			sentinel := filepath.Join(fixture, tc.protected)
			require.NoError(t, os.MkdirAll(filepath.Dir(sentinel), 0o755))
			require.NoError(t, os.WriteFile(sentinel, []byte("web binary"), 0o755))

			command, err := run(tc.target)
			require.NoError(t, err, "%s", command)
			body, err := os.ReadFile(output)
			require.NoError(t, err)
			require.Equal(t, "compiled", string(body))
			require.NoError(t, os.Remove(output))

			command, err = run(tc.target, tc.override)
			require.Error(t, err, "%s", command)
			body, err = os.ReadFile(sentinel)
			require.NoError(t, err)
			require.Equal(t, "web binary", string(body))
			require.NoError(t, os.Remove(sentinel))
		})
	}
	for _, tc := range []struct {
		target, output string
		overrides      []string
	}{
		{"build", "bin/linux/diagnostic", []string{"BINARY_NAME=diagnostic", "DEV_BINARY=bin/linux/rzm"}},
		{"build-release", "bin/linux/diagnostic", []string{"BINARY_NAME=diagnostic", "DEV_BINARY=bin/linux/rzm"}},
		{"build-stripped", "bin/diagnostic", []string{"BINARY_NAME=diagnostic", "DEV_BINARY=bin/linux/rzm"}},
		{"dev-build-backend", "bin/linux/diagnostic", []string{"DEV_BINARY=bin/linux/diagnostic", "BINARY_NAME=rzm"}},
	} {
		t.Run(tc.target+"/safe override", func(t *testing.T) {
			command, err := run(tc.target, tc.overrides...)
			require.NoError(t, err, "%s", command)
			path := filepath.Join(fixture, tc.output)
			body, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "compiled", string(body))
			require.NoError(t, os.Remove(path))
		})
	}
	for _, target := range []string{"build", "build-release"} {
		t.Run(target+"/web output", func(t *testing.T) {
			command, err := run(target, "-o", "web-build", "NO_WEB=", "DEV_BINARY=bin/linux/diagnostic")
			require.NoError(t, err, "%s", command)
			require.Contains(t, command, "fts5 webui")
			path := filepath.Join(fixture, "bin", "linux", "rzm")
			body, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "compiled", string(body))
			require.NoError(t, os.Remove(path))
		})
	}
}

func TestRepositoryLauncherUsesNewestExecutable(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires a native POSIX shell")
	}
	fixture := filepath.Join(t.TempDir(), "launcher fixture")
	script := filepath.Join(fixture, "scripts", "rzm")
	bin := filepath.Join(fixture, "bin", runtime.GOOS)
	require.NoError(t, os.MkdirAll(filepath.Dir(script), 0o755))
	require.NoError(t, os.MkdirAll(bin, 0o755))
	launcher, err := os.ReadFile(filepath.Join(repositoryRoot(t), "scripts", "rzm"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(script, launcher, 0o755))

	install := func(name, output string, modified time.Time) {
		path := filepath.Join(bin, name)
		body := "#!/bin/sh\nprintf '%s\\nskip=%s\\n' '" + output + "' \"${RZM_SKIP_REPO_DELEGATE:-}\"\nprintf '%s\\n' \"$@\"\n"
		require.NoError(t, os.WriteFile(path, []byte(body), 0o755))
		require.NoError(t, os.Chtimes(path, modified, modified))
	}
	expect := func(label, skip string) {
		cmd := exec.Command(script, "--version", "two words")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		require.Equal(t, label+"\nskip="+skip+"\n--version\ntwo words\n", string(out))
	}

	install("rzm-cli", "cli", time.Unix(100, 0))
	expect("cli", "1")
	install("rzm", "web", time.Unix(200, 0))
	expect("web", "")
	install("rzm-cli", "new cli", time.Unix(300, 0))
	expect("new cli", "1")
	require.NoError(t, os.Remove(filepath.Join(bin, "rzm-cli")))
	expect("web", "")
}
