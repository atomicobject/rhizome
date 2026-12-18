package eif

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

const (
	modeDir = 0o040000
	modeReg = 0o100000
	modeLnk = 0o120000
)

func pad4(buf *bytes.Buffer, length int) {
	if rem := length % 4; rem != 0 {
		var zero [4]byte
		buf.Write(zero[:4-rem])
	}
}

func writeCPIOEntry(buf *bytes.Buffer, ino uint32, name string, mode uint32, data []byte, nlink uint32) {
	nameBytes := append([]byte(name), 0)
	hdr := fmt.Sprintf(
		"070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X",
		ino,
		mode,
		0,
		0,
		nlink,
		0,
		len(data),
		0,
		0,
		0,
		0,
		len(nameBytes),
		0,
	)
	buf.WriteString(hdr)
	buf.Write(nameBytes)
	pad4(buf, len(hdr)+len(nameBytes))
	buf.Write(data)
	pad4(buf, len(data))
}

func BuildDeterministicCPIOGz(entries []InitramfsEntry) ([]byte, error) {
	ordered := make([]InitramfsEntry, len(entries))
	copy(ordered, entries)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Path < ordered[j].Path
	})

	seen := make(map[string]struct{}, len(ordered))
	var cpio bytes.Buffer
	for idx, entry := range ordered {
		clean := strings.TrimLeft(entry.Path, "/")
		if clean == "" {
			return nil, fmt.Errorf("%w: invalid or duplicate initramfs path: %q", ErrFormat, entry.Path)
		}
		if _, dup := seen[clean]; dup {
			return nil, fmt.Errorf("%w: invalid or duplicate initramfs path: %q", ErrFormat, entry.Path)
		}
		for _, part := range strings.Split(clean, "/") {
			if part == ".." {
				return nil, fmt.Errorf("%w: path traversal not allowed in initramfs: %q", ErrFormat, entry.Path)
			}
		}
		seen[clean] = struct{}{}
		nlink := entry.Nlink
		if nlink == 0 {
			nlink = 1
		}
		writeCPIOEntry(&cpio, uint32(idx+1), clean, entry.Mode, entry.Data, nlink)
	}
	writeCPIOEntry(&cpio, 0, "TRAILER!!!", 0, nil, 1)

	var gzBuf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&gzBuf, 6)
	if err != nil {
		return nil, fmt.Errorf("%w: gzip writer: %v", ErrFormat, err)
	}
	gw.OS = 255
	if _, err := gw.Write(cpio.Bytes()); err != nil {
		_ = gw.Close()
		return nil, fmt.Errorf("%w: gzip write: %v", ErrFormat, err)
	}
	if err := gw.Close(); err != nil {
		return nil, fmt.Errorf("%w: gzip close: %v", ErrFormat, err)
	}
	return gzBuf.Bytes(), nil
}

func requiredModuleNames() []string {
	names := make([]string, len(RequiredGuestModules))
	for i, spec := range RequiredGuestModules {
		names[i] = spec.Name
	}
	return names
}

func baseGuestEntries(guestInit, cloudguest, recipient, caCerts, cfgPayload []byte, modules map[string][]byte) ([]InitramfsEntry, error) {
	reqNames := requiredModuleNames()
	var missing []string
	for _, name := range reqNames {
		if _, ok := modules[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: missing guest kernel modules: %s", ErrFormat, strings.Join(missing, ", "))
	}

	entries := []InitramfsEntry{
		{Path: "dev", Mode: modeDir | 0o755, Nlink: 2},
		{Path: "proc", Mode: modeDir | 0o555, Nlink: 2},
		{Path: "sys", Mode: modeDir | 0o555, Nlink: 2},
		{Path: "tmp", Mode: modeDir | 0o1777, Nlink: 2},
		{Path: "etc", Mode: modeDir | 0o755, Nlink: 2},
		{Path: "etc/ssl", Mode: modeDir | 0o755, Nlink: 2},
		{Path: "etc/ssl/certs", Mode: modeDir | 0o755, Nlink: 2},
		{Path: "modules", Mode: modeDir | 0o755, Nlink: 2},
		{Path: "init", Mode: modeReg | 0o755, Data: guestInit, Nlink: 1},
		{Path: "cloudguest", Mode: modeReg | 0o755, Data: cloudguest, Nlink: 1},
		{Path: "recipient", Mode: modeReg | 0o755, Data: recipient, Nlink: 1},
		{Path: "etc/ssl/certs/ca-certificates.crt", Mode: modeReg | 0o444, Data: caCerts, Nlink: 1},
		{Path: "ca-certificates.crt", Mode: modeLnk | 0o777, Data: []byte("/etc/ssl/certs/ca-certificates.crt"), Nlink: 1},
		{Path: "etc/rhizome-guest.json", Mode: modeReg | 0o444, Data: cfgPayload, Nlink: 1},
	}
	for _, name := range reqNames {
		entries = append(entries, InitramfsEntry{
			Path:  "modules/" + name,
			Mode:  modeReg | 0o444,
			Data:  modules[name],
			Nlink: 1,
		})
	}
	return entries, nil
}

func BuildGuestInitramfs(cfg LegacyInitramfsConfig) ([]byte, error) {
	vsockPort := cfg.VsockPort
	if vsockPort == 0 {
		vsockPort = DefaultVsockPort
	}
	healthPort := cfg.HealthPort
	if healthPort == 0 {
		healthPort = DefaultHealthPort
	}
	tmpfsMiB := cfg.TmpfsMiB
	if tmpfsMiB == 0 {
		tmpfsMiB = DefaultTmpfsMiB
	}
	maxLineBytes := cfg.MaxLineBytes
	if maxLineBytes == 0 {
		maxLineBytes = DefaultMaxLineBytes
	}

	payload, err := json.Marshal(map[string]any{
		"vault":          cfg.Vault,
		"issuer_hex":     cfg.IssuerHex,
		"vsock_port":     vsockPort,
		"health_port":    healthPort,
		"tmpfs_mib":      tmpfsMiB,
		"max_line_bytes": maxLineBytes,
		"modules":        requiredModuleNames(),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal guest config: %v", ErrFormat, err)
	}
	entries, err := baseGuestEntries(
		cfg.GuestInitBytes,
		cfg.CloudguestBytes,
		cfg.RecipientBytes,
		cfg.CACertsBytes,
		payload,
		cfg.KernelModules,
	)
	if err != nil {
		return nil, err
	}
	return BuildDeterministicCPIOGz(entries)
}

func isLowerHexLen(s string, want int) bool {
	if len(s) != want {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isLowerHex64(s string) bool {
	return isLowerHexLen(s, 64)
}

func isValidBundleDigest(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' || c == ':'
		if !ok {
			return false
		}
	}
	return true
}

func BuildPooledGuestInitramfs(cfg PooledInitramfsConfig) ([]byte, error) {
	if !isLowerHex64(cfg.IssuerHex) {
		return nil, fmt.Errorf("%w: pooled issuer_hex must be 64 lowercase hexadecimal characters", ErrFormat)
	}
	hasE2E := cfg.PolicySignerHex != "" || cfg.DeliveryGatePubKeyHex != "" || cfg.BundleDigest != ""
	if hasE2E {
		if !isLowerHex64(cfg.PolicySignerHex) {
			return nil, fmt.Errorf("%w: policy_signer_hex must be 64 lowercase hexadecimal characters", ErrFormat)
		}
		if !isLowerHexLen(cfg.DeliveryGatePubKeyHex, 130) || !strings.HasPrefix(cfg.DeliveryGatePubKeyHex, "04") {
			return nil, fmt.Errorf("%w: delivery_gate_pubkey_hex must be 130 lowercase hex characters starting with 04", ErrFormat)
		}
		if !isValidBundleDigest(cfg.BundleDigest) {
			return nil, fmt.Errorf("%w: invalid bundle_digest", ErrFormat)
		}
	}
	vsockPort := cfg.VsockPort
	if vsockPort == 0 {
		vsockPort = DefaultVsockPort
	}
	healthPort := cfg.HealthPort
	if healthPort == 0 {
		healthPort = DefaultHealthPort
	}
	if vsockPort <= 0 || healthPort <= 0 || vsockPort == healthPort {
		return nil, fmt.Errorf("%w: invalid vsock_port or health_port", ErrFormat)
	}
	tmpfsMiB := cfg.TmpfsMiB
	if tmpfsMiB == 0 {
		tmpfsMiB = DefaultTmpfsMiB
	}
	if tmpfsMiB <= 0 {
		return nil, fmt.Errorf("%w: tmpfs_mib must be positive", ErrFormat)
	}
	maxIn := cfg.MaxInFrameBytes
	if maxIn == 0 {
		maxIn = DefaultPooledMaxInFrameBytes
	}
	maxOut := cfg.MaxOutFrameBytes
	if maxOut == 0 {
		maxOut = DefaultPooledMaxOutFrameBytes
	}
	if maxIn < 1 || maxIn > DefaultPooledMaxInFrameBytes {
		return nil, fmt.Errorf("%w: max_in_frame_bytes out of bounds", ErrFormat)
	}
	if maxOut < 1 || maxOut > DefaultPooledMaxOutFrameBytes {
		return nil, fmt.Errorf("%w: max_out_frame_bytes out of bounds", ErrFormat)
	}

	guestCfg := map[string]any{
		"pooled":              true,
		"issuer_hex":          cfg.IssuerHex,
		"vsock_port":          vsockPort,
		"health_port":         healthPort,
		"tmpfs_mib":           tmpfsMiB,
		"max_in_frame_bytes":  maxIn,
		"max_out_frame_bytes": maxOut,
		"modules":             requiredModuleNames(),
	}
	if hasE2E {
		guestCfg["policy_signer_hex"] = cfg.PolicySignerHex
		guestCfg["delivery_gate_pubkey_hex"] = cfg.DeliveryGatePubKeyHex
		guestCfg["bundle_digest"] = cfg.BundleDigest
	}
	payload, err := json.Marshal(guestCfg)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal pooled guest config: %v", ErrFormat, err)
	}
	entries, err := baseGuestEntries(
		cfg.GuestInitBytes,
		cfg.CloudguestBytes,
		cfg.RecipientBytes,
		cfg.CACertsBytes,
		payload,
		cfg.KernelModules,
	)
	if err != nil {
		return nil, err
	}
	return BuildDeterministicCPIOGz(entries)
}

func ParseCPIOGzEntries(data []byte) (map[string][]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: decompress cpio.gz: %v", ErrFormat, err)
	}
	defer func() { _ = gr.Close() }()
	raw, err := io.ReadAll(gr)
	if err != nil {
		return nil, fmt.Errorf("%w: read cpio.gz: %v", ErrFormat, err)
	}

	entries := make(map[string][]byte)
	offset := 0
	for offset+110 <= len(raw) {
		magic := string(raw[offset : offset+6])
		if magic != "070701" {
			return nil, fmt.Errorf("%w: unexpected cpio magic %q at offset %d", ErrFormat, magic, offset)
		}
		fileSize64, err := strconv.ParseUint(string(raw[offset+54:offset+62]), 16, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid cpio filesize at offset %d", ErrFormat, offset)
		}
		nameSize64, err := strconv.ParseUint(string(raw[offset+94:offset+102]), 16, 64)
		if err != nil || nameSize64 == 0 {
			return nil, fmt.Errorf("%w: invalid cpio namesize at offset %d", ErrFormat, offset)
		}
		nameStart := offset + 110
		nameEnd := nameStart + int(nameSize64)
		if nameEnd > len(raw) || nameEnd < nameStart {
			return nil, fmt.Errorf("%w: truncated cpio name at offset %d", ErrFormat, offset)
		}
		name := string(raw[nameStart : nameEnd-1])
		dataStart := nameEnd + ((4 - (nameEnd % 4)) % 4)
		dataEnd := dataStart + int(fileSize64)
		if dataEnd > len(raw) || dataEnd < dataStart {
			return nil, fmt.Errorf("%w: truncated cpio entry %q", ErrFormat, name)
		}
		offset = dataEnd + ((4 - (dataEnd % 4)) % 4)
		if name == "TRAILER!!!" {
			break
		}
		entries[name] = append([]byte(nil), raw[dataStart:dataEnd]...)
	}
	return entries, nil
}

func ParseCPIOGzPaths(data []byte) ([]string, error) {
	entries, err := ParseCPIOGzEntries(data)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for k := range entries {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	return paths, nil
}
