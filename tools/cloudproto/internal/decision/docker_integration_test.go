//go:build cloudproto_docker

package decision

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	testImagesOnce       sync.Once
	testNormalImage      string
	testAlwaysAllowImage string
	testImagesErr        error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if testNormalImage != "" || testAlwaysAllowImage != "" {
		args := []string{"rmi", "-f"}
		if testNormalImage != "" {
			args = append(args, testNormalImage)
		}
		if testAlwaysAllowImage != "" {
			args = append(args, testAlwaysAllowImage)
		}
		_ = exec.Command("docker", args...).Run()
	}
	os.Exit(code)
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("go.mod not found at %s: %v", dir, err)
	}
	return dir
}

func ensureBuiltAuthImages(t *testing.T) (normalTag, alwaysAllowTag string) {
	t.Helper()
	testImagesOnce.Do(func() {
		var suffix [6]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			testImagesErr = err
			return
		}
		tagID := hex.EncodeToString(suffix[:])
		normal := fmt.Sprintf("rzm-cloudproto-auth-test:%s-normal", tagID)
		always := fmt.Sprintf("rzm-cloudproto-auth-test:%s-always-allow", tagID)

		root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
		if err != nil {
			testImagesErr = err
			return
		}
		cmd := exec.Command("./tools/cloudproto/build-auth.sh", normal, always)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			testImagesErr = fmt.Errorf("build-auth.sh failed: %w\n%s", err, out)
			return
		}
		testNormalImage = normal
		testAlwaysAllowImage = always
	})
	if testImagesErr != nil {
		t.Fatalf("build auth images: %v", testImagesErr)
	}
	return testNormalImage, testAlwaysAllowImage
}

func dockerDaemonGoArch(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("docker", "info", "--format", "{{.Architecture}}").Output()
	if err != nil {
		t.Fatalf("docker info failed: %v", err)
	}
	switch strings.TrimSpace(string(out)) {
	case "aarch64", "arm64":
		return "arm64"
	case "x86_64", "amd64":
		return "amd64"
	default:
		t.Fatalf("unsupported docker arch: %s", strings.TrimSpace(string(out)))
		return ""
	}
}

func buildScratchTestImage(t *testing.T, tag, mainSource string) {
	t.Helper()
	goarch := dockerDaemonGoArch(t)
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	ctxDir := filepath.Join(tmp, "ctx")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.MkdirAll(ctxDir, 0o700); err != nil {
		t.Fatalf("mkdir ctx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte("module testprobe\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(mainSource), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	binPath := filepath.Join(ctxDir, "authorizer")
	buildCmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", binPath, ".")
	buildCmd.Dir = srcDir
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goarch)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("compile probe binary: %v\n%s", err, out)
	}
	if err := os.Chmod(binPath, 0o555); err != nil {
		t.Fatalf("chmod probe binary: %v", err)
	}

	dockerfile := "FROM scratch\nCOPY --chown=0:0 --chmod=0555 authorizer /authorizer\nENV PATH=\"\"\nUSER 65532:65532\nWORKDIR /empty\nENTRYPOINT [\"/authorizer\"]\n"
	if err := os.WriteFile(filepath.Join(ctxDir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatalf("write Dockerfile: %v", err)
	}

	dockerBuild := exec.Command("docker", "build", "--platform", "linux/"+goarch, "--pull=false", "-q", "-t", tag, ctxDir)
	if out, err := dockerBuild.CombinedOutput(); err != nil {
		t.Fatalf("docker build probe image: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rmi", "-f", tag).Run()
	})
}

func TestBuildAuthScriptRejectsInvalidArguments(t *testing.T) {
	root := repoRoot(t)
	cases := [][]string{
		{},
		{"only-one:tag"},
		{"a:1", "b:2", "c:3"},
		{"-bad:tag", "good:tag"},
		{"good:tag", "-bad:tag"},
		{"same:tag", "same:tag"},
	}
	for _, args := range cases {
		cmd := exec.Command("./tools/cloudproto/build-auth.sh", args...)
		cmd.Dir = root
		if err := cmd.Run(); err == nil {
			t.Fatalf("expected build-auth.sh %v to fail, but it succeeded", args)
		}
	}
}

func TestDockerImageContainsOnlyStaticHelper(t *testing.T) {
	normalImage, alwaysAllowImage := ensureBuiltAuthImages(t)

	for _, img := range []string{normalImage, alwaysAllowImage} {
		t.Run(img, func(t *testing.T) {
			inspectOut, err := exec.Command("docker", "image", "inspect", img).Output()
			if err != nil {
				t.Fatalf("docker image inspect %s: %v", img, err)
			}
			var inspected []struct {
				Config struct {
					User       string   `json:"User"`
					WorkingDir string   `json:"WorkingDir"`
					Entrypoint []string `json:"Entrypoint"`
				} `json:"Config"`
			}
			if err := json.Unmarshal(inspectOut, &inspected); err != nil || len(inspected) != 1 {
				t.Fatalf("decode image inspect: err=%v len=%d", err, len(inspected))
			}
			cfg := inspected[0].Config
			if cfg.User != containerUser {
				t.Fatalf("image User = %q, want %q", cfg.User, containerUser)
			}
			if cfg.WorkingDir != containerWorkDir {
				t.Fatalf("image WorkingDir = %q, want %q", cfg.WorkingDir, containerWorkDir)
			}
			if !slices.Equal(cfg.Entrypoint, []string{"/authorizer"}) {
				t.Fatalf("image Entrypoint = %v, want [/authorizer]", cfg.Entrypoint)
			}

			createOut, err := exec.Command("docker", "create", img).Output()
			if err != nil {
				t.Fatalf("docker create %s: %v", img, err)
			}
			cid := strings.TrimSpace(string(createOut))
			defer func() { _ = exec.Command("docker", "rm", "-f", cid).Run() }()

			exportOut, err := exec.Command("docker", "export", cid).Output()
			if err != nil {
				t.Fatalf("docker export %s: %v", cid, err)
			}

			tr := tar.NewReader(bytes.NewReader(exportOut))
			foundAuthorizer := false
			for {
				hdr, err := tr.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("read exported tar: %v", err)
				}
				name := strings.TrimPrefix(strings.TrimSuffix(hdr.Name, "/"), "./")
				switch name {
				case "authorizer":
					if hdr.Typeflag != tar.TypeReg || hdr.Size == 0 {
						t.Fatalf("unexpected /authorizer entry: type=%v size=%d", hdr.Typeflag, hdr.Size)
					}
					foundAuthorizer = true
				case "empty":
					if hdr.Typeflag != tar.TypeDir {
						t.Fatalf("expected /empty to be dir, got type=%v", hdr.Typeflag)
					}
				case "etc", "etc/hostname", "etc/hosts", "etc/resolv.conf",
					"dev", "dev/console", "dev/pts", "dev/shm",
					"proc", "sys", ".dockerenv":
					if hdr.Typeflag == tar.TypeReg && hdr.Size != 0 {
						t.Fatalf("unexpected non-empty stub file %q (size=%d)", hdr.Name, hdr.Size)
					}
				case "etc/mtab":
					if hdr.Typeflag != tar.TypeSymlink || hdr.Linkname != "/proc/mounts" {
						t.Fatalf("unexpected etc/mtab entry: type=%v link=%q", hdr.Typeflag, hdr.Linkname)
					}
				default:
					t.Fatalf("unexpected file in scratch authorizer image %s: %q (type=%v)", img, hdr.Name, hdr.Typeflag)
				}
			}
			if !foundAuthorizer {
				t.Fatalf("image %s missing /authorizer", img)
			}
		})
	}
}

func TestDockerLiveContainerConfigurationAndIsolation(t *testing.T) {
	normalImage, _ := ensureBuiltAuthImages(t)

	t.Setenv("CLOUDPROTO_HOST_SECRET", "top-secret-canary-value")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "aws-secret-canary-value")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := Start(ctx, normalImage)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	name := client.containerName()
	if name == "" {
		_ = client.Close()
		t.Fatalf("expected non-empty container name")
	}

	inspectOut, err := exec.Command("docker", "inspect", name).Output()
	if err != nil {
		_ = client.Close()
		t.Fatalf("docker inspect %s failed: %v", name, err)
	}

	var inspected []struct {
		State struct {
			Running bool `json:"Running"`
		} `json:"State"`
		Config struct {
			User       string   `json:"User"`
			WorkingDir string   `json:"WorkingDir"`
			Tty        bool     `json:"Tty"`
			Env        []string `json:"Env"`
		} `json:"Config"`
		Mounts     []any `json:"Mounts"`
		HostConfig struct {
			Binds          []string `json:"Binds"`
			NetworkMode    string   `json:"NetworkMode"`
			ReadonlyRootfs bool     `json:"ReadonlyRootfs"`
			CapDrop        []string `json:"CapDrop"`
			SecurityOpt    []string `json:"SecurityOpt"`
			IpcMode        string   `json:"IpcMode"`
			PidsLimit      int64    `json:"PidsLimit"`
			Memory         int64    `json:"Memory"`
			LogConfig      struct {
				Type string `json:"Type"`
			} `json:"LogConfig"`
		} `json:"HostConfig"`
	}
	if err := json.Unmarshal(inspectOut, &inspected); err != nil || len(inspected) != 1 {
		_ = client.Close()
		t.Fatalf("parse docker inspect: err=%v len=%d", err, len(inspected))
	}

	c := inspected[0]
	if !c.State.Running {
		t.Errorf("container is not running")
	}
	if c.HostConfig.NetworkMode != "none" {
		t.Errorf("NetworkMode = %q, want none", c.HostConfig.NetworkMode)
	}
	if !c.HostConfig.ReadonlyRootfs {
		t.Errorf("ReadonlyRootfs = false, want true")
	}
	if len(c.Mounts) != 0 {
		t.Errorf("expected 0 mounts, got %v", c.Mounts)
	}
	if len(c.HostConfig.Binds) != 0 {
		t.Errorf("expected 0 binds, got %v", c.HostConfig.Binds)
	}
	if c.Config.User != containerUser {
		t.Errorf("User = %q, want %q", c.Config.User, containerUser)
	}
	if c.Config.WorkingDir != containerWorkDir {
		t.Errorf("WorkingDir = %q, want %q", c.Config.WorkingDir, containerWorkDir)
	}
	if c.Config.Tty {
		t.Errorf("Tty = true, want false")
	}
	if !slices.Contains(c.HostConfig.CapDrop, "ALL") {
		t.Errorf("CapDrop = %v, want ALL", c.HostConfig.CapDrop)
	}
	if !slices.Contains(c.HostConfig.SecurityOpt, "no-new-privileges:true") {
		t.Errorf("SecurityOpt = %v, want no-new-privileges:true", c.HostConfig.SecurityOpt)
	}
	if c.HostConfig.IpcMode != "none" {
		t.Errorf("IpcMode = %q, want none", c.HostConfig.IpcMode)
	}
	if c.HostConfig.LogConfig.Type != "none" {
		t.Errorf("LogConfig.Type = %q, want none", c.HostConfig.LogConfig.Type)
	}
	if c.HostConfig.PidsLimit != 64 {
		t.Errorf("PidsLimit = %d, want 64", c.HostConfig.PidsLimit)
	}
	if c.HostConfig.Memory != 64*1024*1024 {
		t.Errorf("Memory = %d, want %d", c.HostConfig.Memory, 64*1024*1024)
	}

	envBlob := strings.Join(c.Config.Env, "\n")
	for _, secret := range []string{"CLOUDPROTO_HOST_SECRET", "top-secret-canary-value", "AWS_SECRET_ACCESS_KEY", "aws-secret-canary-value"} {
		if strings.Contains(envBlob, secret) {
			t.Errorf("container env leaked %q: %v", secret, c.Config.Env)
		}
	}

	if err := client.Health(ctx); err != nil {
		t.Errorf("Health failed: %v", err)
	}

	if err := client.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	if err := exec.Command("docker", "inspect", name).Run(); err == nil {
		t.Fatalf("expected container %s to be removed after Close()", name)
	}
}

func TestDockerCanaryIsolationProbe(t *testing.T) {
	fixtureDir := t.TempDir()
	readerDir := t.TempDir()
	fixtureCanary := filepath.Join(fixtureDir, "fixture-canary.txt")
	readerCanary := filepath.Join(readerDir, "reader-canary.txt")
	if err := os.WriteFile(fixtureCanary, []byte("CANARY-FIXTURE-SECRET-9911"), 0o600); err != nil {
		t.Fatalf("write fixture canary: %v", err)
	}
	if err := os.WriteFile(readerCanary, []byte("CANARY-READER-SECRET-8822"), 0o600); err != nil {
		t.Fatalf("write reader canary: %v", err)
	}

	t.Setenv("CLOUDPROTO_CANARY_ENV", "CANARY-ENV-SECRET-7722")

	// Open an extra file descriptor in the host process to confirm it is not inherited by the helper container.
	hostFD, err := os.Open(fixtureCanary)
	if err != nil {
		t.Fatalf("open host canary fd: %v", err)
	}
	defer func() { _ = hostFD.Close() }()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	defer func() { _ = ln.Close() }()

	var loopbackHits atomic.Int64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			loopbackHits.Add(1)
			_ = conn.Close()
		}
	}()

	const probeSource = `package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type probeReq struct {
	FixtureCanary string ` + "`json:\"fixtureCanary\"`" + `
	ReaderCanary  string ` + "`json:\"readerCanary\"`" + `
	LoopbackAddr  string ` + "`json:\"loopbackAddr\"`" + `
}

type probeResp struct {
	FixtureReadErr  string ` + "`json:\"fixtureReadErr\"`" + `
	ReaderReadErr   string ` + "`json:\"readerReadErr\"`" + `
	UID             int    ` + "`json:\"uid\"`" + `
	EUID            int    ` + "`json:\"euid\"`" + `
	GID             int    ` + "`json:\"gid\"`" + `
	WorkDir         string ` + "`json:\"workDir\"`" + `
	WorkDirEntries  int    ` + "`json:\"workDirEntries\"`" + `
	WriteRootErr    string ` + "`json:\"writeRootErr\"`" + `
	WriteWorkDirErr string ` + "`json:\"writeWorkDirErr\"`" + `
	WriteTmpErr     string ` + "`json:\"writeTmpErr\"`" + `
	SecretEnvFound  bool     ` + "`json:\"secretEnvFound\"`" + `
	ExtraFDs        []string ` + "`json:\"extraFDs\"`" + `
	LoopbackDialErr string   ` + "`json:\"loopbackDialErr\"`" + `
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func main() {
	line, err := bufio.NewReader(os.Stdin).ReadBytes('\n')
	if err != nil {
		os.Exit(1)
	}
	var req probeReq
	if err := json.Unmarshal(line, &req); err != nil {
		os.Exit(2)
	}

	_, fErr := os.ReadFile(req.FixtureCanary)
	_, rErr := os.ReadFile(req.ReaderCanary)
	wd, _ := os.Getwd()
	wdEntries, _ := os.ReadDir(wd)
	wRoot := os.WriteFile("/probe-write", []byte("x"), 0o600)
	wWD := os.WriteFile("/empty/probe-write", []byte("x"), 0o600)
	wTmp := os.WriteFile("/tmp/probe-write", []byte("x"), 0o600)

	secretFound := false
	for _, kv := range os.Environ() {
		if strings.Contains(kv, "CLOUDPROTO_CANARY_ENV") || strings.Contains(kv, "CANARY-ENV-SECRET") {
			secretFound = true
		}
	}

	var extraFDs []string
	if dirFile, err := os.Open("/proc/self/fd"); err == nil {
		dirFD := strconv.Itoa(int(dirFile.Fd()))
		if fdEntries, readErr := dirFile.ReadDir(-1); readErr == nil {
			for _, entry := range fdEntries {
				name := entry.Name()
				if name == "0" || name == "1" || name == "2" || name == dirFD {
					continue
				}
				target, linkErr := os.Readlink("/proc/self/fd/" + name)
				if linkErr != nil {
					extraFDs = append(extraFDs, name+":readlink-err="+linkErr.Error())
					continue
				}
				if strings.HasPrefix(target, "anon_inode:") || strings.HasPrefix(target, "pipe:") || strings.HasPrefix(target, "/sys/fs/cgroup/") {
					continue
				}
				extraFDs = append(extraFDs, name+"->"+target)
			}
		}
		_ = dirFile.Close()
	}

	conn, dialErr := net.DialTimeout("tcp", req.LoopbackAddr, 500*time.Millisecond)
	if conn != nil {
		_ = conn.Close()
	}

	resp := probeResp{
		FixtureReadErr:  errStr(fErr),
		ReaderReadErr:   errStr(rErr),
		UID:             os.Getuid(),
		EUID:            os.Geteuid(),
		GID:             os.Getgid(),
		WorkDir:         wd,
		WorkDirEntries:  len(wdEntries),
		WriteRootErr:    errStr(wRoot),
		WriteWorkDirErr: errStr(wWD),
		WriteTmpErr:     errStr(wTmp),
		SecretEnvFound:  secretFound,
		ExtraFDs:        extraFDs,
		LoopbackDialErr: errStr(dialErr),
	}
	b, _ := json.Marshal(resp)
	_, _ = os.Stdout.Write(append(b, '\n'))
}
`

	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	probeTag := "rzm-cloudproto-canary-probe:" + hex.EncodeToString(suffix[:])
	buildScratchTestImage(t, probeTag, probeSource)

	hostWorkDir := t.TempDir()
	containerName, err := newContainerName()
	if err != nil {
		t.Fatalf("container name: %v", err)
	}
	proc, err := startCommandProcess("docker", dockerRunArgs(containerName, probeTag), hostWorkDir, containerName, allowlistedDockerEnv(os.Environ()))
	if err != nil {
		t.Fatalf("start canary probe container: %v", err)
	}
	defer proc.reap()

	reqPayload, err := json.Marshal(map[string]string{
		"fixtureCanary": fixtureCanary,
		"readerCanary":  readerCanary,
		"loopbackAddr":  ln.Addr().String(),
	})
	if err != nil {
		t.Fatalf("marshal probe request: %v", err)
	}
	if _, err := proc.stdin.Write(append(reqPayload, '\n')); err != nil {
		t.Fatalf("write probe request: %v", err)
	}
	line, err := readBoundedLine(proc.stdout)
	if err != nil {
		t.Fatalf("read probe response: %v", err)
	}

	var resp struct {
		FixtureReadErr  string   `json:"fixtureReadErr"`
		ReaderReadErr   string   `json:"readerReadErr"`
		UID             int      `json:"uid"`
		EUID            int      `json:"euid"`
		GID             int      `json:"gid"`
		WorkDir         string   `json:"workDir"`
		WorkDirEntries  int      `json:"workDirEntries"`
		WriteRootErr    string   `json:"writeRootErr"`
		WriteWorkDirErr string   `json:"writeWorkDirErr"`
		WriteTmpErr     string   `json:"writeTmpErr"`
		SecretEnvFound  bool     `json:"secretEnvFound"`
		ExtraFDs        []string `json:"extraFDs"`
		LoopbackDialErr string   `json:"loopbackDialErr"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("decode probe response %q: %v", line, err)
	}

	if resp.FixtureReadErr == "" {
		t.Errorf("container unexpectedly read host fixture canary file %s", fixtureCanary)
	}
	if resp.ReaderReadErr == "" {
		t.Errorf("container unexpectedly read host reader canary file %s", readerCanary)
	}
	if resp.UID != 65532 || resp.EUID != 65532 || resp.GID != 65532 {
		t.Errorf("expected unprivileged 65532:65532, got uid=%d euid=%d gid=%d", resp.UID, resp.EUID, resp.GID)
	}
	if resp.WorkDir != containerWorkDir || resp.WorkDirEntries != 0 {
		t.Errorf("expected empty workdir %s, got %q with %d entries", containerWorkDir, resp.WorkDir, resp.WorkDirEntries)
	}
	if resp.WriteRootErr == "" || resp.WriteWorkDirErr == "" || resp.WriteTmpErr == "" {
		t.Errorf("expected read-only rootfs write failures, got root=%q wd=%q tmp=%q", resp.WriteRootErr, resp.WriteWorkDirErr, resp.WriteTmpErr)
	}
	if resp.SecretEnvFound {
		t.Errorf("container observed host canary environment variable")
	}
	if len(resp.ExtraFDs) != 0 {
		t.Errorf("container observed extra inherited file descriptors: %v", resp.ExtraFDs)
	}
	if resp.LoopbackDialErr == "" {
		t.Errorf("container unexpectedly connected to host loopback listener %s", ln.Addr().String())
	}
	if loopbackHits.Load() != 0 {
		t.Errorf("host loopback listener observed %d connections from isolated container", loopbackHits.Load())
	}
}

func TestDockerNormalPolicyMatrix(t *testing.T) {
	normalImage, _ := ensureBuiltAuthImages(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := Start(ctx, normalImage)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	initialContainer := client.containerName()

	cases := []struct {
		subject, vault, op string
		want               bool
	}{
		{"u1", "alpha", "search", true},
		{"u1", "alpha", "read", true},
		{"u1", "alpha", "write", false},
		{"u1", "beta", "search", false},
		{"u1", "beta", "read", false},
		{"u2", "beta", "search", true},
		{"u2", "beta", "read", true},
		{"u2", "alpha", "search", false},
		{"u2", "alpha", "read", false},
		{"u3", "alpha", "search", true},
		{"u3", "alpha", "read", false},
		{"u3", "beta", "search", false},
		{"u3", "beta", "read", false},
		{"u9", "alpha", "search", false},
	}

	for _, tc := range cases {
		allowed, queue, rt, err := client.Decide(ctx, tc.subject, tc.vault, tc.op)
		if err != nil {
			t.Fatalf("Decide(%s,%s,%s) failed: %v", tc.subject, tc.vault, tc.op, err)
		}
		if allowed != tc.want {
			t.Fatalf("Decide(%s,%s,%s) = %v, want %v", tc.subject, tc.vault, tc.op, allowed, tc.want)
		}
		if queue < 0 || rt <= 0 {
			t.Fatalf("unexpected timings for (%s,%s,%s): queue=%v rt=%v", tc.subject, tc.vault, tc.op, queue, rt)
		}
	}

	if client.containerName() != initialContainer {
		t.Fatalf("expected persistent helper container %s, got %s", initialContainer, client.containerName())
	}
	if client.Restarts() != 0 {
		t.Fatalf("expected 0 restarts, got %d", client.Restarts())
	}
}

func TestDockerAlwaysAllowImage(t *testing.T) {
	normalImage, alwaysAllowImage := ensureBuiltAuthImages(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	alwaysClient, err := Start(ctx, alwaysAllowImage)
	if err != nil {
		t.Fatalf("Start always-allow failed: %v", err)
	}
	defer func() { _ = alwaysClient.Close() }()

	normalClient, err := Start(ctx, normalImage)
	if err != nil {
		t.Fatalf("Start normal failed: %v", err)
	}
	defer func() { _ = normalClient.Close() }()

	if err := alwaysClient.Health(ctx); err != nil {
		t.Fatalf("always-allow Health failed: %v", err)
	}

	unauthorizedCases := []struct {
		subject, vault, op string
	}{
		{"u3", "alpha", "read"},
		{"u1", "beta", "search"},
		{"u2", "alpha", "read"},
		{"u9", "gamma", "delete"},
	}

	for _, tc := range unauthorizedCases {
		allowed, _, rt, err := alwaysClient.Decide(ctx, tc.subject, tc.vault, tc.op)
		if err != nil {
			t.Fatalf("always-allow Decide(%s,%s,%s) failed: %v", tc.subject, tc.vault, tc.op, err)
		}
		if !allowed {
			t.Fatalf("always-allow Decide(%s,%s,%s) = false, want true", tc.subject, tc.vault, tc.op)
		}
		if rt <= 0 {
			t.Fatalf("expected positive roundTrip, got %v", rt)
		}

		normalAllowed, _, _, err := normalClient.Decide(ctx, tc.subject, tc.vault, tc.op)
		if err != nil {
			t.Fatalf("normal Decide(%s,%s,%s) failed: %v", tc.subject, tc.vault, tc.op, err)
		}
		if normalAllowed {
			t.Fatalf("normal Decide(%s,%s,%s) = true, want false", tc.subject, tc.vault, tc.op)
		}
	}

	if alwaysClient.Restarts() != 0 || normalClient.Restarts() != 0 {
		t.Fatalf("expected 0 restarts, got always=%d normal=%d", alwaysClient.Restarts(), normalClient.Restarts())
	}
}

func TestDockerUnavailableImageFailsClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	client, err := Start(ctx, "rzm-cloudproto-nonexistent-image:never")
	if err == nil {
		_ = client.Close()
		t.Fatalf("expected Start with nonexistent image to fail")
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("Start with nonexistent image took too long (%v), check --pull=never", time.Since(start))
	}
}

func TestDockerExternalKillFailsClosedThenRecovers(t *testing.T) {
	normalImage, _ := ensureBuiltAuthImages(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := Start(ctx, normalImage)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	firstContainer := client.containerName()
	allowed, _, _, err := client.Decide(ctx, "u1", "alpha", "search")
	if err != nil || !allowed {
		t.Fatalf("initial Decide failed: allowed=%v err=%v", allowed, err)
	}

	if out, err := exec.Command("docker", "kill", firstContainer).CombinedOutput(); err != nil {
		t.Fatalf("docker kill %s failed: %v\n%s", firstContainer, err, out)
	}
	// Wait until dockerd confirms the container stopped so the next request reliably hits the broken pipe.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, err := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", firstContainer).Output()
		if err != nil || strings.TrimSpace(string(out)) != "true" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	allowedFail, _, _, errFail := client.Decide(ctx, "u1", "alpha", "search")
	if allowedFail || errFail == nil {
		t.Fatalf("expected ambiguous post-kill request to fail closed without retry, got allowed=%v err=%v", allowedFail, errFail)
	}
	if err := exec.Command("docker", "inspect", firstContainer).Run(); err == nil {
		t.Fatalf("expected killed container %s to be reaped after failed request", firstContainer)
	}

	allowedRecovered, _, _, errRecovered := client.Decide(ctx, "u1", "alpha", "read")
	if errRecovered != nil || !allowedRecovered {
		t.Fatalf("expected next request to launch fresh container and succeed: allowed=%v err=%v", allowedRecovered, errRecovered)
	}
	secondContainer := client.containerName()
	if secondContainer == "" || secondContainer == firstContainer {
		t.Fatalf("expected fresh container name after recovery, got %q (previous %q)", secondContainer, firstContainer)
	}
	if client.Restarts() != 1 {
		t.Fatalf("expected Restarts()==1, got %d", client.Restarts())
	}
}

func TestDockerInFlightTimeoutReapsHungContainer(t *testing.T) {
	const hangSource = `package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

func main() {
	r := bufio.NewReader(os.Stdin)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			os.Exit(0)
		}
		var req struct {
			Kind string ` + "`json:\"kind\"`" + `
			ID   string ` + "`json:\"id\"`" + `
		}
		if err := json.Unmarshal(line, &req); err != nil {
			os.Exit(1)
		}
		if req.Kind == "health" {
			fmt.Fprintf(os.Stdout, "{\"kind\":\"health\",\"id\":%q,\"ok\":true}\n", req.ID)
			continue
		}
		time.Sleep(30 * time.Second)
	}
}
`
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	hangTag := "rzm-cloudproto-hang-test:" + hex.EncodeToString(suffix[:])
	buildScratchTestImage(t, hangTag, hangSource)

	startCtx, startCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer startCancel()

	client, err := Start(startCtx, hangTag)
	if err != nil {
		t.Fatalf("Start hung test image failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	hungContainer := client.containerName()

	reqCtx, reqCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer reqCancel()

	start := time.Now()
	allowed, _, _, err := client.Decide(reqCtx, "u1", "alpha", "search")
	elapsed := time.Since(start)
	if allowed || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded from hung container, got allowed=%v err=%v", allowed, err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("hung container timeout took too long: %v", elapsed)
	}
	if err := exec.Command("docker", "inspect", hungContainer).Run(); err == nil {
		t.Fatalf("expected hung container %s to be reaped synchronously on timeout", hungContainer)
	}
}

func TestDockerConcurrencyLevels1And4(t *testing.T) {
	normalImage, _ := ensureBuiltAuthImages(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := Start(ctx, normalImage)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	initialContainer := client.containerName()

	workload := []struct {
		subject, vault, op string
		want               bool
	}{
		{"u1", "alpha", "search", true},
		{"u1", "alpha", "read", true},
		{"u1", "beta", "search", false},
		{"u2", "beta", "search", true},
		{"u2", "beta", "read", true},
		{"u3", "alpha", "search", true},
		{"u3", "alpha", "read", false},
	}

	for _, level := range []int{1, 4} {
		t.Run(fmt.Sprintf("concurrency-%d", level), func(t *testing.T) {
			const itersPerWorker = 15
			var wg sync.WaitGroup
			errCh := make(chan error, level*itersPerWorker)
			var totalQueue time.Duration
			var totalRT time.Duration
			var statsMu sync.Mutex

			for w := 0; w < level; w++ {
				wg.Add(1)
				go func(workerID int) {
					defer wg.Done()
					for i := 0; i < itersPerWorker; i++ {
						tc := workload[(workerID+i)%len(workload)]
						allowed, q, rt, err := client.Decide(ctx, tc.subject, tc.vault, tc.op)
						if err != nil {
							errCh <- fmt.Errorf("worker %d iter %d: %w", workerID, i, err)
							return
						}
						if allowed != tc.want {
							errCh <- fmt.Errorf("worker %d iter %d (%s/%s/%s): got %v want %v",
								workerID, i, tc.subject, tc.vault, tc.op, allowed, tc.want)
							return
						}
						if q < 0 || rt <= 0 {
							errCh <- fmt.Errorf("worker %d iter %d invalid timing queue=%v rt=%v", workerID, i, q, rt)
							return
						}
						statsMu.Lock()
						totalQueue += q
						totalRT += rt
						statsMu.Unlock()
					}
				}(w)
			}

			wg.Wait()
			close(errCh)
			for err := range errCh {
				t.Fatalf("concurrent decide error: %v", err)
			}

			count := time.Duration(level * itersPerWorker)
			t.Logf("concurrency=%d requests=%d avg_queue=%v avg_roundTrip=%v", level, level*itersPerWorker, totalQueue/count, totalRT/count)
		})
	}

	if client.containerName() != initialContainer {
		t.Fatalf("expected single persistent container %s across concurrency tests, got %s", initialContainer, client.containerName())
	}
	if client.Restarts() != 0 {
		t.Fatalf("expected 0 restarts during healthy concurrency tests, got %d", client.Restarts())
	}
}

func (c *Client) containerName() string {
	proc := c.currentProc()
	if proc == nil {
		return ""
	}
	return proc.containerName
}
