package managed

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxGenpolicyBinaryBytes = 256 << 20

func ParseSHA256SumManifest(text string) (map[string]string, error) {
	entries := make(map[string]string)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		match := sha256LineRE.FindStringSubmatch(line)
		if match == nil {
			return nil, errf(ErrGenpolicy, "malformed SHA256SUM entry: %q", line)
		}
		entries[match[3]] = strings.ToLower(match[1])
	}
	if len(entries) == 0 {
		return nil, errf(ErrGenpolicy, "SHA256SUM manifest is empty")
	}
	return entries, nil
}

func sha256File(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func parseP384PublicKey(pubKeyPEM []byte) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode(pubKeyPEM)
	if block == nil {
		return nil, errf(ErrGenpolicy, "invalid PEM public key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, wrapf(ErrGenpolicy, err, "parse PKIX public key")
	}
	ecPub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || ecPub.Curve != elliptic.P384() {
		return nil, errf(ErrGenpolicy, "expected ECDSA P-384 public key")
	}
	return ecPub, nil
}

func VerifyGenpolicyBundle(bundleDir string, pubKeyPEM []byte) (string, string, error) {
	if len(pubKeyPEM) == 0 {
		pubKeyPEM = GenpolicyPubKey()
	}
	pubKey, err := parseP384PublicKey(pubKeyPEM)
	if err != nil {
		return "", "", err
	}

	tarPath := filepath.Join(bundleDir, "nitro-sandboxes-runtime.tar.gz")
	manifestPath := filepath.Join(bundleDir, "SHA256SUM")
	sigPath := filepath.Join(bundleDir, "SHA256SUM.sig")
	for _, p := range []string{tarPath, manifestPath, sigPath} {
		fi, statErr := os.Lstat(p)
		if statErr != nil || !fi.Mode().IsRegular() {
			return "", "", errf(ErrGenpolicy, "missing genpolicy bundle file: %s", p)
		}
	}

	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "read SHA256SUM")
	}
	sigBytes, err := os.ReadFile(sigPath)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "read SHA256SUM.sig")
	}
	digest := sha512.Sum384(manifestBytes)
	if !ecdsa.VerifyASN1(pubKey, digest[:], sigBytes) {
		return "", "", errf(ErrGenpolicy, "AWS signature verification failed for %s", manifestPath)
	}

	manifest, err := ParseSHA256SumManifest(string(manifestBytes))
	if err != nil {
		return "", "", err
	}
	expectedTar, ok := manifest["nitro-sandboxes-runtime.tar.gz"]
	if !ok || expectedTar == "" {
		return "", "", errf(ErrGenpolicy, "SHA256SUM manifest does not include nitro-sandboxes-runtime.tar.gz")
	}
	actualTar, err := sha256File(tarPath)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "hash nitro-sandboxes-runtime.tar.gz")
	}
	if actualTar != expectedTar {
		return "", "", errf(ErrGenpolicy, "nitro-sandboxes-runtime.tar.gz SHA-256 mismatch: expected %s, got %s", expectedTar, actualTar)
	}

	binBytes, err := extractGenpolicyFromArchive(tarPath)
	if err != nil {
		return "", "", err
	}

	verifiedDir := filepath.Join(bundleDir, ".verified")
	if err := os.MkdirAll(verifiedDir, 0o755); err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "create verified dir")
	}
	targetBin := filepath.Join(verifiedDir, "ecs-nitro-sandbox-genpolicy")
	tmpOut := filepath.Join(verifiedDir, fmt.Sprintf(".ecs-nitro-sandbox-genpolicy.%d.tmp", os.Getpid()))
	defer os.Remove(tmpOut)

	if err := os.WriteFile(tmpOut, binBytes, 0o555); err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "write extracted genpolicy binary")
	}
	if err := os.Chmod(tmpOut, 0o555); err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "chmod extracted genpolicy binary")
	}

	actualBin, err := sha256File(tmpOut)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "hash extracted genpolicy binary")
	}
	if expectedBin := manifest["ecs-nitro-sandbox-genpolicy"]; expectedBin != "" && actualBin != expectedBin {
		return "", "", errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy SHA-256 mismatch: expected %s, got %s", expectedBin, actualBin)
	}

	eMachine, _, err := InspectELFHeader(tmpOut)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "inspect genpolicy ELF header")
	}
	if eMachine != EMAArch64 && eMachine != EMX86_64 {
		return "", "", errf(ErrGenpolicy, "unexpected genpolicy ELF architecture: e_machine=%d", eMachine)
	}
	if err := os.Rename(tmpOut, targetBin); err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "install verified genpolicy binary")
	}
	return targetBin, actualBin, nil
}

func extractGenpolicyFromArchive(tarPath string) ([]byte, error) {
	f, err := os.Open(tarPath)
	if err != nil {
		return nil, wrapf(ErrGenpolicy, err, "open runtime archive")
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, wrapf(ErrGenpolicy, err, "open gzip runtime archive")
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var matched []byte
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, wrapf(ErrGenpolicy, err, "read runtime archive")
		}
		if isUnsafeArchivePath(hdr.Name) {
			return nil, errf(ErrGenpolicy, "unsafe path in runtime archive: %q", hdr.Name)
		}
		cleaned := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if cleaned != "ecs-nitro-sandbox-genpolicy" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy archive entry is not a regular file")
		}
		if found {
			return nil, errf(ErrGenpolicy, "duplicate ecs-nitro-sandbox-genpolicy archive entry")
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxGenpolicyBinaryBytes+1))
		if err != nil {
			return nil, wrapf(ErrGenpolicy, err, "extract ecs-nitro-sandbox-genpolicy")
		}
		if len(data) > maxGenpolicyBinaryBytes {
			return nil, errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy exceeds size limit")
		}
		matched = data
		found = true
	}
	if !found {
		return nil, errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy not found in nitro-sandboxes-runtime.tar.gz")
	}
	return matched, nil
}

func isUnsafeArchivePath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || filepath.IsAbs(name) {
		return true
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return true
		}
	}
	cleaned := path.Clean(name)
	return cleaned == ".." || strings.HasPrefix(cleaned, "../")
}

func ParseGenpolicyEnvelope(output string) (string, error) {
	return validateBase64NonEmpty(output, "ecs-nitro-sandbox-genpolicy envelope")
}

func ParseGenpolicyPCRs(output string) (string, error) {
	raw := strings.TrimSpace(output)
	raw = strings.TrimPrefix(raw, "--- KMS Key Policy Condition ---\r\n")
	raw = strings.TrimPrefix(raw, "--- KMS Key Policy Condition ---\n")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy --output pcrs returned empty output")
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		wrapped := "{" + strings.TrimRight(raw, ", \t\r\n") + "}"
		if err2 := json.Unmarshal([]byte(wrapped), &parsed); err2 != nil {
			return "", wrapf(ErrGenpolicy, err2, "failed to parse genpolicy PCR output as JSON")
		}
	}
	if parsed == nil {
		return "", errf(ErrGenpolicy, "genpolicy PCR output must be a JSON object")
	}

	flat := make(map[string]any)
	flattenJSONMap(parsed, flat)

	for _, key := range []string{
		"kms:RecipientAttestation:PCR8:ServiceName",
		"kms:RecipientAttestation:PCR8.ServiceName",
		"PCR8:ServiceName",
	} {
		if svc, ok := flat[key]; ok {
			if svcStr, isStr := svc.(string); !isStr || svcStr != ExpectedPCR8ServiceName {
				return "", errf(
					ErrGenpolicy,
					"unexpected PCR8 service name %v; stock ECS trusted image requires %q",
					svc, ExpectedPCR8ServiceName,
				)
			}
		}
	}

	var pcr17Val any
	for _, key := range []string{"kms:RecipientAttestation:PCR17", "PCR17", "pcr17"} {
		if v, ok := flat[key]; ok {
			pcr17Val = v
			break
		}
	}
	pcr17Str, ok := pcr17Val.(string)
	if !ok || !hex96RE.MatchString(pcr17Str) {
		return "", errf(ErrGenpolicy, "invalid or missing SHA-384 PCR17 value in genpolicy output: %v", pcr17Val)
	}
	return strings.ToLower(pcr17Str), nil
}

func flattenJSONMap(node, out map[string]any) {
	for k, v := range node {
		if child, ok := v.(map[string]any); ok {
			flattenJSONMap(child, out)
		} else {
			out[k] = v
		}
	}
}
