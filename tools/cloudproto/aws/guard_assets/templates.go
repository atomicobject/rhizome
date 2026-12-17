package guard

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"time"
)

//go:embed guard_stack.json
var GuardStackTemplate string

//go:embed network_stack.json
var NetworkStackTemplate string

//go:embed rehearsal_stack.json
var RehearsalStackTemplate string

var (
	elf64LEHeader       = []byte{0x7f, 'E', 'L', 'F', 2, 1}
	elfMachineAArch64LE = []byte{0xb7, 0x00}
	deterministicZipMod = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
)

func LoadTemplate(name string) (string, error) {
	switch name {
	case "guard_stack.json":
		return GuardStackTemplate, nil
	case "network_stack.json":
		return NetworkStackTemplate, nil
	case "rehearsal_stack.json":
		return RehearsalStackTemplate, nil
	default:
		return "", newGuardError(fmt.Sprintf("unknown guard template %q", name))
	}
}

func ValidateBootstrapBinary(binary []byte) error {
	if len(binary) < 20 {
		return newGuardError("cleanup Lambda bootstrap binary is empty or truncated")
	}
	if !bytes.Equal(binary[:6], elf64LEHeader) || !bytes.Equal(binary[18:20], elfMachineAArch64LE) {
		return newGuardError("cleanup Lambda bootstrap must be a Linux arm64 ELF64 binary")
	}
	return nil
}

func PackageBootstrapZip(binary []byte) ([]byte, error) {
	if err := ValidateBootstrapBinary(binary); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{
		Name:           "bootstrap",
		Method:         zip.Deflate,
		Modified:       deterministicZipMod,
		CreatorVersion: 3 << 8,
	}
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return nil, wrapGuardError(ErrGuard, "create bootstrap zip entry", err)
	}
	if _, err := w.Write(binary); err != nil {
		return nil, wrapGuardError(ErrGuard, "write bootstrap zip entry", err)
	}
	if err := zw.Close(); err != nil {
		return nil, wrapGuardError(ErrGuard, "finalize bootstrap zip archive", err)
	}
	return buf.Bytes(), nil
}

func PackageCleanupLambda(bootstrapPath string) ([]byte, error) {
	if bootstrapPath == "" {
		return nil, newGuardError("bootstrapPath is required")
	}
	info, err := os.Lstat(bootstrapPath)
	if err != nil {
		return nil, wrapGuardError(ErrGuard, fmt.Sprintf("stat bootstrap %q", bootstrapPath), err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, newGuardError(fmt.Sprintf("bootstrap %q must not be a symlink", bootstrapPath))
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, newGuardError(fmt.Sprintf("bootstrap %q must be a non-empty regular file", bootstrapPath))
	}
	raw, err := os.ReadFile(bootstrapPath)
	if err != nil {
		return nil, wrapGuardError(ErrGuard, fmt.Sprintf("read bootstrap %q", bootstrapPath), err)
	}
	return PackageBootstrapZip(raw)
}
