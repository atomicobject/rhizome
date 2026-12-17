package eif

import (
	"context"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeTestELF(payload []byte, machine uint16, dynamic bool) []byte {
	const (
		phoff     = 64
		phentsize = 56
		phnum     = 1
	)
	hdr := make([]byte, 64)
	copy(hdr[0:4], []byte{0x7f, 'E', 'L', 'F'})
	hdr[4] = 2
	hdr[5] = 1
	hdr[6] = 1
	binary.LittleEndian.PutUint16(hdr[16:18], 2)
	binary.LittleEndian.PutUint16(hdr[18:20], machine)
	binary.LittleEndian.PutUint32(hdr[20:24], 1)
	binary.LittleEndian.PutUint64(hdr[24:32], 0x400000)
	binary.LittleEndian.PutUint64(hdr[32:40], phoff)
	binary.LittleEndian.PutUint16(hdr[52:54], 64)
	binary.LittleEndian.PutUint16(hdr[54:56], phentsize)
	binary.LittleEndian.PutUint16(hdr[56:58], phnum)

	phdr := make([]byte, phentsize)
	pType := uint32(1)
	if dynamic {
		pType = 3
	}
	binary.LittleEndian.PutUint32(phdr[0:4], pType)
	binary.LittleEndian.PutUint32(phdr[4:8], 5)
	binary.LittleEndian.PutUint64(phdr[16:24], 0x400000)
	binary.LittleEndian.PutUint64(phdr[24:32], 0x400000)
	binary.LittleEndian.PutUint64(phdr[32:40], uint64(len(payload)))
	binary.LittleEndian.PutUint64(phdr[40:48], uint64(len(payload)))
	binary.LittleEndian.PutUint64(phdr[48:56], 0x1000)

	out := make([]byte, 0, len(hdr)+len(phdr)+len(payload))
	out = append(out, hdr...)
	out = append(out, phdr...)
	out = append(out, payload...)
	return out
}

func makeTestEFIKernel(payload []byte, machine uint16) []byte {
	dos := make([]byte, 0x80)
	dos[0], dos[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(dos[0x3c:0x40], 0x80)
	pe := make([]byte, 26)
	copy(pe[0:4], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(pe[4:6], machine)
	out := make([]byte, 0, len(dos)+len(pe)+len(payload))
	out = append(out, dos...)
	out = append(out, pe...)
	out = append(out, payload...)
	return out
}

func makeTestKO(name string, includeDMB bool) []byte {
	extra := "plain\x00"
	if includeDMB {
		extra = "Enabled %lu-byte Virtio DMB (lockless bitmap)\x00"
	}
	return makeTestELF([]byte(name+"\x00"+extra), 183, false)
}

func TestPinnedOfficialArtifactConstants(t *testing.T) {
	if FirecrackerVersion != "v1.18.0" {
		t.Fatalf("FirecrackerVersion = %q, want v1.18.0", FirecrackerVersion)
	}
	if FirecrackerARM64SHA256 != "2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2" {
		t.Fatalf("unexpected FirecrackerARM64SHA256: %s", FirecrackerARM64SHA256)
	}
	if AL2023KernelRPMSHA256 != "57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1" {
		t.Fatalf("unexpected AL2023KernelRPMSHA256: %s", AL2023KernelRPMSHA256)
	}
	if !strings.HasSuffix(AL2023AMISSMParameter, "al2023-ami-kernel-6.18-arm64") {
		t.Fatalf("unexpected AL2023AMISSMParameter: %s", AL2023AMISSMParameter)
	}
}

func TestPCR0ReferenceVectorsAndTamperingDetection(t *testing.T) {
	kernel := make([]byte, 4096)
	for i := range kernel {
		kernel[i] = 0x4B
	}
	cmdline := "console=ttyS0"
	ramdisk := make([]byte, 2048)
	for i := range ramdisk {
		ramdisk[i] = 0x21
	}

	reference := func(fold []byte) string {
		img := sha512.New384()
		_, _ = img.Write(kernel)
		_, _ = img.Write([]byte(cmdline))
		_, _ = img.Write(ramdisk)
		_, _ = img.Write(fold)
		var zeros [48]byte
		ext := sha512.New384()
		_, _ = ext.Write(zeros[:])
		_, _ = ext.Write(img.Sum(nil))
		return hex.EncodeToString(ext.Sum(nil))
	}

	plain, err := Build(kernel, cmdline, [][]byte{ramdisk}, BuildOptions{MatchedFlags: 0, ARM64: false})
	if err != nil {
		t.Fatalf("Build plain failed: %v", err)
	}
	if plain.Measurements.PCR0 != reference(nil) {
		t.Fatalf("plain PCR0 mismatch: got %s want %s", plain.Measurements.PCR0, reference(nil))
	}
	parsedPlain, err := Parse(plain.Data)
	if err != nil {
		t.Fatalf("Parse plain failed: %v", err)
	}
	if parsedPlain.Measurements.PCR0 != plain.Measurements.PCR0 {
		t.Fatalf("parsed plain PCR0 mismatch")
	}

	flagged, err := Build(kernel, cmdline, [][]byte{ramdisk}, BuildOptions{MatchedFlags: 0x00C0, ARM64: true})
	if err != nil {
		t.Fatalf("Build flagged failed: %v", err)
	}
	if flagged.Flags != 0x00C1 {
		t.Fatalf("flagged.Flags = 0x%04x, want 0x00c1", flagged.Flags)
	}
	if flagged.Measurements.PCR0 != reference([]byte{0x00, 0xC0}) {
		t.Fatalf("flagged PCR0 mismatch")
	}
	if flagged.Measurements.PCR1 != plain.Measurements.PCR1 || flagged.Measurements.PCR2 != plain.Measurements.PCR2 {
		t.Fatalf("flagged PCR1/PCR2 should match plain")
	}
	if flagged.Measurements.PCR6 == "" {
		t.Fatalf("flagged PCR6 must be non-empty when PCIE bit is set")
	}

	sandboxDed, err := Build(kernel, cmdline, [][]byte{ramdisk}, BuildOptions{
		MatchedFlags: SandboxBaseMatchedFlags,
		ARM64:        true,
	})
	if err != nil {
		t.Fatalf("Build dedicated failed: %v", err)
	}
	if sandboxDed.Flags != 0x0241 || sandboxDed.Measurements.PCR0 != reference([]byte{0x02, 0x40}) {
		t.Fatalf("dedicated sandbox flags/PCR0 mismatch: flags=0x%04x", sandboxDed.Flags)
	}

	sandboxOC, err := Build(kernel, cmdline, [][]byte{ramdisk}, BuildOptions{
		MatchedFlags: SandboxOvercommitMatchedFlags,
		ARM64:        true,
	})
	if err != nil {
		t.Fatalf("Build overcommit failed: %v", err)
	}
	if sandboxOC.Flags != 0x0A41 || sandboxOC.Measurements.PCR0 != reference([]byte{0x0A, 0x40}) {
		t.Fatalf("overcommit sandbox flags/PCR0 mismatch: flags=0x%04x", sandboxOC.Flags)
	}
	if sandboxOC.Measurements.PCR0 == sandboxDed.Measurements.PCR0 {
		t.Fatalf("overcommit PCR0 must differ from dedicated PCR0")
	}

	tampered := append([]byte(nil), sandboxDed.Data...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := Parse(tampered); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "CRC32 mismatch") {
		t.Fatalf("expected CRC32 mismatch error, got %v", err)
	}
}

func TestLegacyAndPooledInitramfsZeroShellAndDeterminism(t *testing.T) {
	mods := make(map[string][]byte, len(RequiredGuestModules))
	for _, spec := range RequiredGuestModules {
		mods[spec.Name] = makeTestKO(spec.Name, true)
	}
	issuer := strings.Repeat("ab", 32)
	cert := []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")

	leg1, err := BuildGuestInitramfs(LegacyInitramfsConfig{
		Vault:           "vault-a",
		IssuerHex:       issuer,
		GuestInitBytes:  makeTestELF([]byte("init"), 183, false),
		CloudguestBytes: makeTestELF([]byte("cg"), 183, false),
		RecipientBytes:  makeTestELF([]byte("rec"), 183, false),
		CACertsBytes:    cert,
		KernelModules:   mods,
	})
	if err != nil {
		t.Fatalf("BuildGuestInitramfs failed: %v", err)
	}
	leg2, err := BuildGuestInitramfs(LegacyInitramfsConfig{
		Vault:           "vault-a",
		IssuerHex:       issuer,
		GuestInitBytes:  makeTestELF([]byte("init"), 183, false),
		CloudguestBytes: makeTestELF([]byte("cg"), 183, false),
		RecipientBytes:  makeTestELF([]byte("rec"), 183, false),
		CACertsBytes:    cert,
		KernelModules:   mods,
	})
	if err != nil {
		t.Fatalf("second BuildGuestInitramfs failed: %v", err)
	}
	if SHA256Bytes(leg1) != SHA256Bytes(leg2) {
		t.Fatalf("legacy initramfs build is not deterministic")
	}

	legEntries, err := ParseCPIOGzEntries(leg1)
	if err != nil {
		t.Fatalf("ParseCPIOGzEntries failed: %v", err)
	}
	for _, req := range []string{"init", "cloudguest", "recipient", "etc/ssl/certs/ca-certificates.crt", "etc/rhizome-guest.json"} {
		if _, ok := legEntries[req]; !ok {
			t.Fatalf("missing required entry %q", req)
		}
	}
	for _, forbidden := range []string{"bin/sh", "bin/bash", "usr/bin/sh", "usr/bin/bash", "sh", "bash"} {
		if _, exists := legEntries[forbidden]; exists {
			t.Fatalf("forbidden shell entry %q found", forbidden)
		}
	}

	pool1, err := BuildPooledGuestInitramfs(PooledInitramfsConfig{
		IssuerHex:       issuer,
		GuestInitBytes:  makeTestELF([]byte("init"), 183, false),
		CloudguestBytes: makeTestELF([]byte("cg"), 183, false),
		RecipientBytes:  makeTestELF([]byte("rec"), 183, false),
		CACertsBytes:    cert,
		KernelModules:   mods,
	})
	if err != nil {
		t.Fatalf("BuildPooledGuestInitramfs failed: %v", err)
	}
	poolEntries, err := ParseCPIOGzEntries(pool1)
	if err != nil {
		t.Fatalf("ParseCPIOGzEntries pooled failed: %v", err)
	}
	var guestCfg map[string]any
	if err := json.Unmarshal(poolEntries["etc/rhizome-guest.json"], &guestCfg); err != nil {
		t.Fatalf("unmarshal pooled guest config: %v", err)
	}
	if guestCfg["pooled"] != true {
		t.Fatalf("expected pooled=true, got %v", guestCfg["pooled"])
	}
	if _, hasVault := guestCfg["vault"]; hasVault {
		t.Fatalf("pooled guest config must not set vault")
	}
	if guestCfg["issuer_hex"] != issuer {
		t.Fatalf("issuer_hex mismatch: %v", guestCfg["issuer_hex"])
	}
	if int(guestCfg["max_in_frame_bytes"].(float64)) != DefaultPooledMaxInFrameBytes {
		t.Fatalf("max_in_frame_bytes mismatch: %v", guestCfg["max_in_frame_bytes"])
	}
	if int(guestCfg["max_out_frame_bytes"].(float64)) != DefaultPooledMaxOutFrameBytes {
		t.Fatalf("max_out_frame_bytes mismatch: %v", guestCfg["max_out_frame_bytes"])
	}

	if _, err := BuildPooledGuestInitramfs(PooledInitramfsConfig{
		IssuerHex:     "abcd",
		KernelModules: mods,
	}); !errors.Is(err, ErrFormat) {
		t.Fatalf("expected ErrFormat for short pooled issuer, got %v", err)
	}

	if _, err := BuildDeterministicCPIOGz([]InitramfsEntry{
		{Path: "../escape", Mode: 0o100644, Data: []byte("x")},
	}); !errors.Is(err, ErrFormat) {
		t.Fatalf("expected ErrFormat for path traversal, got %v", err)
	}
}

func TestBinaryAndKernelValidation(t *testing.T) {
	dir := t.TempDir()
	goodELF := filepath.Join(dir, "good")
	if err := os.WriteFile(goodELF, makeTestELF([]byte("ok"), 183, false), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStaticARM64ELF(goodELF, "good"); err != nil {
		t.Fatalf("expected good static arm64 ELF, got %v", err)
	}

	dynELF := filepath.Join(dir, "dyn")
	if err := os.WriteFile(dynELF, makeTestELF([]byte("ok"), 183, true), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStaticARM64ELF(dynELF, "dyn"); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "statically linked") {
		t.Fatalf("expected statically linked error, got %v", err)
	}

	x86ELF := filepath.Join(dir, "x86")
	if err := os.WriteFile(x86ELF, makeTestELF([]byte("ok"), 62, false), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStaticARM64ELF(x86ELF, "x86"); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "Linux ARM64") {
		t.Fatalf("expected Linux ARM64 error, got %v", err)
	}

	kPath := filepath.Join(dir, "vmlinuz")
	if err := os.WriteFile(kPath, makeTestEFIKernel([]byte("k"), 0xAA64), 0o644); err != nil {
		t.Fatal(err)
	}
	modPaths := make(map[string]string, len(RequiredGuestModules))
	for _, spec := range RequiredGuestModules {
		p := filepath.Join(dir, spec.Name)
		if err := os.WriteFile(p, makeTestKO(spec.Name, true), 0o644); err != nil {
			t.Fatal(err)
		}
		modPaths[spec.Name] = p
	}
	if err := ValidateGuestKernelAssets(GuestKernelAssets{KernelPath: kPath, Modules: modPaths}); err != nil {
		t.Fatalf("expected valid kernel assets, got %v", err)
	}

	if err := os.WriteFile(modPaths["virtio_pci.ko"], makeTestKO("virtio_pci.ko", false), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateGuestKernelAssets(GuestKernelAssets{KernelPath: kPath, Modules: modPaths}); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "Device Memory Buffer") {
		t.Fatalf("expected DMB error, got %v", err)
	}
}

func TestCompileHostAgentAndGuestInitLinuxARM64(t *testing.T) {
	ctx := context.Background()
	cacheDir := t.TempDir()
	moduleDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}

	hostAgentPath, err := CompileHostAgent(ctx, moduleDir, cacheDir)
	if err != nil {
		t.Fatalf("CompileHostAgent failed: %v", err)
	}
	if err := ValidateStaticARM64ELF(hostAgentPath, "hostagent"); err != nil {
		t.Fatalf("compiled hostagent invalid: %v", err)
	}

	guestInitPath, err := CompileGuestInit(ctx, filepath.Join(moduleDir, "guestinit"), cacheDir)
	if err != nil {
		t.Fatalf("CompileGuestInit failed: %v", err)
	}
	if err := ValidateStaticARM64ELF(guestInitPath, "guestinit"); err != nil {
		t.Fatalf("compiled guestinit invalid: %v", err)
	}
}
