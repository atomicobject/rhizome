//go:build repo_content

package repocontent_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func TestT3SettleScriptCleansWorktreeCaches(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a native POSIX shell")
	}
	root := repositoryRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "t3.json"))
	require.NoError(t, err)

	var cfg struct {
		Scripts []struct {
			Name        string `json:"name"`
			Command     string `json:"command"`
			RunOnSettle bool   `json:"runOnSettle"`
		} `json:"scripts"`
	}
	require.NoError(t, json.Unmarshal(raw, &cfg))

	var settleCmd string
	var settleCount int
	for _, s := range cfg.Scripts {
		if s.RunOnSettle {
			settleCount++
			settleCmd = s.Command
		}
	}
	require.Equal(t, 1, settleCount, "T3 Code only runs one runOnSettle script")
	require.NotEmpty(t, settleCmd)

	fixture := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = fixture
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
		return strings.TrimSpace(string(out))
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	for _, rel := range []string{".gitignore", "desktop/.gitignore"} {
		body, err := os.ReadFile(filepath.Join(root, rel))
		require.NoError(t, err)
		dst := filepath.Join(fixture, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o755))
		require.NoError(t, os.WriteFile(dst, body, 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(fixture, "tracked.txt"), []byte("keep\n"), 0o644))
	runGit("add", ".gitignore", "desktop/.gitignore", "tracked.txt")
	runGit("commit", "-m", "init")

	// Build a minimal PATH with sh/chmod/rm/git only, verifying Go and Cargo are not required.
	minimalBin := t.TempDir()
	for _, tool := range []string{"sh", "chmod", "rm", "git"} {
		found, err := exec.LookPath(tool)
		require.NoError(t, err)
		require.NoError(t, os.Symlink(found, filepath.Join(minimalBin, tool)))
	}
	runSettle := func() {
		t.Helper()
		cmd := exec.Command("/bin/sh", "-c", settleCmd)
		cmd.Dir = fixture
		cmd.Env = []string{"PATH=" + minimalBin, "PWD=" + fixture}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}

	cacheDirs := []string{
		".gocache",
		".gomodcache",
		".golangci-cache",
		".gotmp",
		"bin",
		"web/node_modules",
		"web/dist",
		"web/cloud/dist",
		"web/test-results",
		"web/playwright-report",
		"pkg/app/web/assets/dist",
		"desktop/node_modules",
		"desktop/dist",
		"desktop/src-tauri/target",
		"desktop/src-tauri/binaries",
		"desktop/src-tauri/gen",
		"desktop/src-tauri/permissions/autogenerated",
	}
	for _, dir := range cacheDirs {
		p := filepath.Join(fixture, dir, "nested", "artifact")
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("cached"), 0o644))
	}
	// Simulate Go's read-only 0555/0444 .gomodcache entries.
	modFile := filepath.Join(fixture, ".gomodcache", "nested", "artifact")
	require.NoError(t, os.Chmod(modFile, 0o444))
	require.NoError(t, os.Chmod(filepath.Dir(modFile), 0o555))
	require.NoError(t, os.Chmod(filepath.Join(fixture, ".gomodcache"), 0o555))
	t.Cleanup(func() {
		_ = exec.Command("chmod", "-R", "u+w", filepath.Join(fixture, ".gomodcache")).Run()
	})

	runSettle()
	for _, dir := range cacheDirs {
		_, err := os.Stat(filepath.Join(fixture, dir))
		require.True(t, os.IsNotExist(err), "expected %s to be removed", dir)
	}
	require.Empty(t, runGit("status", "--porcelain"))

	// Succeeds when all cache directories are already absent.
	runSettle()
	require.Empty(t, runGit("status", "--porcelain"))

	// Never deletes pkg/app/web/assets/dist when it contains git-tracked files.
	trackedAsset := filepath.Join(fixture, "pkg/app/web/assets/dist/index.html")
	require.NoError(t, os.MkdirAll(filepath.Dir(trackedAsset), 0o755))
	require.NoError(t, os.WriteFile(trackedAsset, []byte("<html></html>"), 0o644))
	runGit("add", "-f", "pkg/app/web/assets/dist/index.html")
	runGit("commit", "-m", "track dist")

	runSettle()
	_, err = os.Stat(trackedAsset)
	require.NoError(t, err, "tracked pkg/app/web/assets/dist must not be deleted")
	require.Empty(t, runGit("status", "--porcelain"))
}

func TestMakefileLocalGoModCacheUsesModCacheRW(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a native POSIX shell")
	}
	root := repositoryRoot(t)
	fixture := t.TempDir()
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(fixture, "Makefile"), makefile, 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(fixture, "services", "team-api"), 0o755))

	// Stub go records GOMODCACHE and GOFLAGS on build, and returns stub values on `go env`.
	stubGo := `#!/bin/sh
if [ "$1" = "env" ]; then
  case "$2" in
    GOMODCACHE) printf '%s\n' "$STUB_GOMODCACHE"; exit 0 ;;
    GOCACHE) printf '%s\n' "$STUB_GOCACHE"; exit 0 ;;
    GOFLAGS) printf '%s\n' "$STUB_SAVED_GOFLAGS"; exit 0 ;;
    GOOS) printf 'linux\n'; exit 0 ;;
    GOARCH) printf 'amd64\n'; exit 0 ;;
  esac
fi
printf 'GOMODCACHE=%s\nGOFLAGS=%s\n' "$GOMODCACHE" "$GOFLAGS" > "$STUB_OUT"
exit 0
`
	tools := filepath.Join(fixture, "tools")
	require.NoError(t, os.Mkdir(tools, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tools, "go"), []byte(stubGo), 0o755))

	sharedCache := t.TempDir()
	// Place the cache under a regular file so mkdir -p fails for every user, including root.
	blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(blockerFile, []byte("x"), 0o644))
	unwritableCache := filepath.Join(blockerFile, "modcache")

	run := func(target, stubModCache string, extraEnv ...string) map[string]string {
		t.Helper()
		outFile := filepath.Join(t.TempDir(), "env.txt")
		cmd := exec.Command("make", target, "NO_WEB=1", "SKIP_TEAM_API=1", "GOOS=linux", "GOARCH=amd64")
		cmd.Dir = fixture
		cmd.Env = append([]string{
			"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"),
			"PWD=" + fixture,
			"STUB_GOCACHE=" + sharedCache,
			"STUB_GOMODCACHE=" + stubModCache,
			"STUB_OUT=" + outFile,
		}, extraEnv...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		body, err := os.ReadFile(outFile)
		require.NoError(t, err)
		got := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
			k, v, ok := strings.Cut(line, "=")
			if ok {
				got[k] = v
			}
		}
		return got
	}

	// Unwritable shared GOMODCACHE falls back to repo-local .gomodcache with -modcacherw.
	got := run("build", unwritableCache)
	require.Equal(t, filepath.Join(fixture, ".gomodcache"), got["GOMODCACHE"])
	require.Equal(t, "-modcacherw", got["GOFLAGS"])

	// Preserves caller GOFLAGS without duplicating -modcacherw.
	got = run("build", unwritableCache, "GOFLAGS=-v -modcacherw")
	require.Equal(t, "-v -modcacherw", got["GOFLAGS"])

	// Preserves quoted multiword GOFLAGS without shell-splitting them.
	got = run("build", unwritableCache, `GOFLAGS="-ldflags=-s -w"`)
	require.Equal(t, `"-ldflags=-s -w" -modcacherw`, got["GOFLAGS"])

	// Preserves saved `go env -w GOFLAGS` when no GOFLAGS override is set.
	got = run("build", unwritableCache, "STUB_SAVED_GOFLAGS=-race")
	require.Equal(t, "-race -modcacherw", got["GOFLAGS"])

	// team-api keeps -mod=mod and adds -modcacherw for repo-local .gomodcache.
	got = run("team-api-build", unwritableCache)
	require.Equal(t, filepath.Join(fixture, ".gomodcache"), got["GOMODCACHE"])
	require.Equal(t, "-mod=mod -modcacherw", got["GOFLAGS"])

	// Writable shared GOMODCACHE does not inject -modcacherw.
	got = run("build", sharedCache)
	require.Equal(t, sharedCache, got["GOMODCACHE"])
	require.Empty(t, got["GOFLAGS"])

	got = run("team-api-build", sharedCache)
	require.Equal(t, sharedCache, got["GOMODCACHE"])
	require.Equal(t, "-mod=mod", got["GOFLAGS"])
}
