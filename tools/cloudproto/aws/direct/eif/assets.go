package eif

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func DownloadVerified(ctx context.Context, rawURL, dest, expectedSHA256 string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	if st, err := os.Stat(dest); err == nil && st.Mode().IsRegular() {
		if actual, err := SHA256File(dest); err == nil && actual == expectedSHA256 {
			return dest, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "rhizome-cloudproto-direct")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: download %s returned HTTP %d", ErrFormat, rawURL, resp.StatusCode)
	}

	tmp := dest + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), resp.Body)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expectedSHA256 {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("%w: SHA-256 mismatch for %s: expected %s, got %s", ErrFormat, rawURL, expectedSHA256, actual)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dest, nil
}

func EnsureFirecrackerTarball(ctx context.Context, cacheDir string) (string, error) {
	dest := filepath.Join(cacheDir, fmt.Sprintf("firecracker-%s-aarch64.tgz", FirecrackerVersion))
	return DownloadVerified(ctx, FirecrackerARM64URL, dest, FirecrackerARM64SHA256)
}

func EnsureGuestKernelAssets(ctx context.Context, cacheDir string) (GuestKernelAssets, error) {
	extracted := filepath.Join(cacheDir, "guest-kernel", AL2023KernelVersion)
	kernelPath := filepath.Join(extracted, "vmlinuz")
	modulesDir := filepath.Join(extracted, "modules")
	modulesMap := make(map[string]string, len(RequiredGuestModules))
	allPresent := true
	if st, err := os.Stat(kernelPath); err != nil || !st.Mode().IsRegular() {
		allPresent = false
	}
	for _, spec := range RequiredGuestModules {
		p := filepath.Join(modulesDir, spec.Name)
		modulesMap[spec.Name] = p
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			allPresent = false
		}
	}
	assets := GuestKernelAssets{
		KernelPath:    kernelPath,
		Modules:       modulesMap,
		KernelVersion: AL2023KernelVersion,
	}
	if allPresent {
		if err := ValidateGuestKernelAssets(assets); err != nil {
			return GuestKernelAssets{}, err
		}
		return assets, nil
	}

	rpmPath, err := DownloadVerified(
		ctx,
		AL2023KernelRPMURL,
		filepath.Join(cacheDir, fmt.Sprintf("kernel6.18-%s.rpm", AL2023KernelVersion)),
		AL2023KernelRPMSHA256,
	)
	if err != nil {
		return GuestKernelAssets{}, err
	}
	bsdtar, err := exec.LookPath("bsdtar")
	if err != nil {
		bsdtar, err = exec.LookPath("tar")
	}
	zstdBin, zErr := exec.LookPath("zstd")
	if err != nil || zErr != nil {
		return GuestKernelAssets{}, fmt.Errorf(
			"%w: extracting AL2023 kernel6.18 RPM requires bsdtar and zstd on PATH (or pre-extracted guest-kernel/vmlinuz and guest-kernel/modules/*.ko)",
			ErrFormat,
		)
	}

	prefix := "./lib/modules/" + AL2023KernelVersion
	members := make([]string, 0, 1+len(RequiredGuestModules))
	members = append(members, prefix+"/vmlinuz")
	for _, spec := range RequiredGuestModules {
		members = append(members, prefix+"/"+spec.RPMPath)
	}
	tmpRoot, err := os.MkdirTemp("", "rhizome-k618-")
	if err != nil {
		return GuestKernelAssets{}, err
	}
	defer func() { _ = os.RemoveAll(tmpRoot) }()

	tarArgs := append([]string{"-xf", rpmPath, "-C", tmpRoot}, members...)
	if out, err := exec.CommandContext(ctx, bsdtar, tarArgs...).CombinedOutput(); err != nil {
		return GuestKernelAssets{}, fmt.Errorf("%w: extract kernel rpm: %v: %s", ErrFormat, err, strings.TrimSpace(string(out)))
	}
	if err := os.MkdirAll(modulesDir, 0o755); err != nil {
		return GuestKernelAssets{}, err
	}
	srcVmlinuz := filepath.Join(tmpRoot, "lib", "modules", AL2023KernelVersion, "vmlinuz")
	kData, err := os.ReadFile(srcVmlinuz)
	if err != nil {
		return GuestKernelAssets{}, err
	}
	if err := os.WriteFile(kernelPath, kData, 0o644); err != nil {
		return GuestKernelAssets{}, err
	}
	for _, spec := range RequiredGuestModules {
		srcZst := filepath.Join(tmpRoot, "lib", "modules", AL2023KernelVersion, filepath.FromSlash(spec.RPMPath))
		koBytes, err := exec.CommandContext(ctx, zstdBin, "-dc", srcZst).Output()
		if err != nil {
			return GuestKernelAssets{}, fmt.Errorf("%w: decompress %s: %v", ErrFormat, spec.Name, err)
		}
		if err := os.WriteFile(filepath.Join(modulesDir, spec.Name), koBytes, 0o644); err != nil {
			return GuestKernelAssets{}, err
		}
	}
	if err := ValidateGuestKernelAssets(assets); err != nil {
		return GuestKernelAssets{}, err
	}
	return assets, nil
}

func compileARM64GoPackage(ctx context.Context, label, moduleDir, pkgTarget, cacheDir string, hashRoots []string) (string, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("%w: go toolchain is required to cross-compile %s for Linux ARM64", ErrFormat, label)
	}
	var sourceFiles []string
	for _, root := range hashRoots {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "guestinit" && p != root {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if name == "go.mod" || name == "go.sum" || (strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")) {
				sourceFiles = append(sourceFiles, p)
			}
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("%w: scan %s sources: %v", ErrFormat, label, err)
		}
	}
	if len(sourceFiles) == 0 {
		return "", fmt.Errorf("%w: %s Go sources missing in %s", ErrFormat, label, moduleDir)
	}
	sort.Strings(sourceFiles)
	h := sha256.New()
	for _, sf := range sourceFiles {
		rel, _ := filepath.Rel(moduleDir, sf)
		_, _ = h.Write([]byte(filepath.ToSlash(rel)))
		_, _ = h.Write([]byte{0})
		b, err := os.ReadFile(sf)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(b)
	}
	srcHash := hex.EncodeToString(h.Sum(nil))[:16]
	outPath := filepath.Join(cacheDir, fmt.Sprintf("%s-linux-arm64-%s", label, srcHash))
	if st, err := os.Stat(outPath); err == nil && st.Mode().IsRegular() {
		if err := ValidateStaticARM64ELF(outPath, label); err == nil {
			return outPath, nil
		}
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	tmpOut := outPath + ".tmp"
	cmd := exec.CommandContext(
		ctx,
		goBin,
		"build",
		"-trimpath",
		"-buildvcs=false",
		"-ldflags=-s -w -buildid=",
		"-o",
		tmpOut,
		pkgTarget,
	)
	cmd.Dir = moduleDir
	cmd.Env = append(os.Environ(),
		"CGO_ENABLED=0",
		"GOOS=linux",
		"GOARCH=arm64",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpOut)
		return "", fmt.Errorf("%w: failed to build %s: %s", ErrFormat, label, strings.TrimSpace(string(out)))
	}
	if err := ValidateStaticARM64ELF(tmpOut, label); err != nil {
		_ = os.Remove(tmpOut)
		return "", err
	}
	if err := os.Rename(tmpOut, outPath); err != nil {
		_ = os.Remove(tmpOut)
		return "", err
	}
	return outPath, nil
}

func CompileGuestInit(ctx context.Context, sourceDir, cacheDir string) (string, error) {
	return compileARM64GoPackage(ctx, "guestinit", sourceDir, ".", cacheDir, []string{sourceDir})
}

func CompileHostAgent(ctx context.Context, moduleDir, cacheDir string) (string, error) {
	roots := []string{
		filepath.Join(moduleDir, "go.mod"),
		filepath.Join(moduleDir, "go.sum"),
		filepath.Join(moduleDir, "hostagent"),
		filepath.Join(moduleDir, "cmd", "hostagent"),
	}
	var existing []string
	for _, r := range roots {
		if _, err := os.Stat(r); err == nil {
			existing = append(existing, r)
		}
	}
	return compileARM64GoPackage(ctx, "hostagent", moduleDir, "./cmd/hostagent", cacheDir, existing)
}
