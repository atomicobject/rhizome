package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

const testEnvelopeLabel = "rhizome-cloudproto-test-envelope-v1"

var (
	testCLIOnce   sync.Once
	testCLIPath   string
	testCLIErr    error
	testCLITmpDir string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if testCLITmpDir != "" {
		_ = os.RemoveAll(testCLITmpDir)
	}
	os.Exit(code)
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found")
		}
		dir = parent
	}
}

func resolveTestCLI(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture CLI requires Unix permissions")
	}
	testCLIOnce.Do(func() {
		if envPath := strings.TrimSpace(os.Getenv("RZM_CLOUDPROTO_CLI")); envPath != "" {
			abs, err := filepath.Abs(envPath)
			if err != nil {
				testCLIErr = err
				return
			}
			testCLIPath = abs
			return
		}
		repoRoot, err := findRepoRoot()
		if err != nil {
			testCLIErr = err
			return
		}
		candidate := filepath.Join(repoRoot, "bin", runtime.GOOS, "rzm-cli")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			testCLIPath = candidate
			return
		}
		tmpDir, err := os.MkdirTemp("", "cloudguest-test-cli-*")
		if err != nil {
			testCLIErr = err
			return
		}
		testCLITmpDir = tmpDir
		built := filepath.Join(tmpDir, "rzm-cli")
		cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-o", built, ".")
		cmd.Dir = repoRoot
		out, err := cmd.CombinedOutput()
		if err != nil {
			testCLIErr = fmt.Errorf("build rzm-cli: %w\n%s", err, string(out))
			return
		}
		testCLIPath = built
	})
	if testCLIErr != nil {
		t.Fatalf("resolve rzm-cli: %v", testCLIErr)
	}
	return testCLIPath
}

func TestCloudguestArgumentValidation(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	issuerHex := hex.EncodeToString(pub)

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing flags", nil},
		{"missing issuer", []string{"--vault", "alpha"}},
		{"missing vault", []string{"--issuer", issuerHex}},
		{"bad vault", []string{"--vault", "../alpha", "--issuer", issuerHex}},
		{"short issuer", []string{"--vault", "alpha", "--issuer", "abcd"}},
		{"non-hex issuer", []string{"--vault", "alpha", "--issuer", strings.Repeat("z", 64)}},
		{"unknown flag recipient", []string{"--vault", "alpha", "--issuer", issuerHex, "--recipient", "/tmp/fake"}},
		{"unknown flag debug", []string{"--vault", "alpha", "--issuer", issuerHex, "--debug"}},
		{"positional arg", []string{"--vault", "alpha", "--issuer", issuerHex, "extra"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runGuest(context.Background(), tc.args, strings.NewReader(""), io.Discard, guestOptions{
				verifyScratch: func(string) error { return nil },
			})
			if !errors.Is(err, errUsage) {
				t.Fatalf("expected errUsage, got %v", err)
			}
		})
	}
}

func TestCloudguestLiveDependencyGraphExcludesAWSAndTestRecipient(t *testing.T) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}
	cmd := exec.Command("go", "list", "-mod=vendor", "-tags", "fts5", "-deps", "./tools/cloudproto/cmd/cloudguest")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list deps: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(line, "aws-sdk-go") || strings.Contains(line, "testrecipient") {
			t.Fatalf("disallowed dependency in live cloudguest: %s", line)
		}
	}
}

func TestCloudguestWithExternalTestRecipientSubprocess(t *testing.T) {
	cli := resolveTestCLI(t)
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}

	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	recBin := filepath.Join(tmp, "testrecipient")
	buildCmd := exec.Command("go", "build", "-mod=vendor", "-tags", "cloudproto_test_recipient", "-o", recBin, "./tools/cloudproto/cmd/cloudguest/testrecipient")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build testrecipient: %v\n%s", err, out)
	}

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 8)
	if err != nil {
		t.Fatalf("snapshot.Build: %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	errCh := make(chan error, 1)
	go func() {
		errCh <- runGuest(context.Background(), []string{
			"--vault", "alpha",
			"--issuer", hex.EncodeToString(pub),
		}, inR, outW, guestOptions{
			recipientPath: recBin,
			verifyScratch: func(string) error { return nil },
		})
		_ = outW.Close()
	}()

	exercisePipeGuest(t, inW, outR, priv, "alpha", "r1", keyA1, ctA1)

	_ = inW.Close()
	if err := <-errCh; err != nil {
		t.Fatalf("runGuest exited with error: %v", err)
	}
}

func TestRealStaticARM64GuestOfflineInDocker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker unavailable")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker daemon unavailable")
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}
	cli := resolveTestCLI(t)
	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 8)
	if err != nil {
		t.Fatalf("snapshot.Build: %v", err)
	}

	buildOut := t.TempDir()
	guestBin := filepath.Join(buildOut, "cloudguest")
	recBin := filepath.Join(buildOut, "testrecipient")

	buildScript := filepath.Join(repoRoot, "tools/cloudproto/cmd/cloudguest/build.sh")
	buildCmd := exec.Command(buildScript, "--test-recipient", recBin, guestBin)
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh failed: %v\n%s", err, out)
	}

	imageTag := fmt.Sprintf("rhizome-cloudproto-guest-offline-test:%d", time.Now().UnixNano())
	dockerCtx := t.TempDir()
	copyFile(t, guestBin, filepath.Join(dockerCtx, "cloudguest"), 0o555)
	copyFile(t, recBin, filepath.Join(dockerCtx, "recipient"), 0o555)
	dockerfile := "FROM scratch\n" +
		"COPY --chmod=0555 cloudguest /cloudguest\n" +
		"COPY --chmod=0555 recipient /recipient\n" +
		"USER 65532:65532\n" +
		"ENTRYPOINT [\"/cloudguest\"]\n"
	if err := os.WriteFile(filepath.Join(dockerCtx, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatalf("write test Dockerfile: %v", err)
	}
	imgCmd := exec.Command("docker", "build", "--platform", "linux/arm64", "-q", "-t", imageTag, dockerCtx)
	if out, err := imgCmd.CombinedOutput(); err != nil {
		t.Fatalf("docker build test image: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "image", "rm", "-f", imageTag).Run()
	})

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	issuerHex := hex.EncodeToString(pub)

	noTmpfs := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
		"--network=none", "--memory=512m", "--memory-swap=512m",
		"-e", "TMPDIR=/",
		imageTag, "--vault", "alpha", "--issuer", issuerHex,
	)
	if out, err := noTmpfs.CombinedOutput(); err == nil {
		t.Fatalf("expected non-tmpfs guest to fail closed, output=%s", out)
	}

	swapProbe, swapProbeErr := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
		"debian:trixie-slim", "sh", "-c", "wc -l < /proc/swaps",
	).Output()
	if swapProbeErr == nil && strings.TrimSpace(string(swapProbe)) != "1" {
		unboundedSwap := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
			"--read-only", "--network=none",
			"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
			imageTag, "--vault", "alpha", "--issuer", issuerHex,
		)
		if out, err := unboundedSwap.CombinedOutput(); err == nil {
			t.Fatalf("expected unrestricted-swap guest to fail closed, output=%s", out)
		}
	}

	badArg := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
		"--read-only", "--network=none", "--memory=512m", "--memory-swap=512m",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
		imageTag, "--vault", "alpha", "--issuer", issuerHex, "--debug",
	)
	badStdout, err := badArg.Output()
	if err == nil || len(badStdout) != 0 {
		t.Fatalf("expected unknown flag failure with empty stdout, err=%v stdout=%q", err, badStdout)
	}

	runCmd := exec.Command("docker", "run", "--rm", "-i", "--platform", "linux/arm64",
		"--read-only", "--network=none", "--memory=512m", "--memory-swap=512m",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
		imageTag, "--vault", "alpha", "--issuer", issuerHex,
	)
	stdinPipe, err := runCmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdoutPipe, err := runCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderrBuf bytes.Buffer
	runCmd.Stderr = &stderrBuf

	if err := runCmd.Start(); err != nil {
		t.Fatalf("start docker guest: %v", err)
	}
	exercisePipeGuest(t, stdinPipe, stdoutPipe, priv, "alpha", "r1", keyA1, ctA1)
	_ = stdinPipe.Close()
	if err := runCmd.Wait(); err != nil {
		t.Fatalf("docker guest exited with error: %v (stderr=%q)", err, stderrBuf.String())
	}
	if stderrBuf.Len() != 0 {
		t.Fatalf("expected clean empty stderr from healthy guest, got %q", stderrBuf.String())
	}
}

func copyFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

func exercisePipeGuest(t *testing.T, w io.Writer, r io.Reader, priv ed25519.PrivateKey, vault, rev string, vaultKey snapshot.Key, ciphertext []byte) {
	t.Helper()
	br := bufio.NewReaderSize(r, 64<<10)
	exchange := func(msg map[string]any) map[string]any {
		raw, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("marshal msg: %v", err)
		}
		if _, err := w.Write(append(raw, '\n')); err != nil {
			t.Fatalf("write msg: %v", err)
		}
		line, err := br.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read reply: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(line, &out); err != nil {
			t.Fatalf("unmarshal reply %q: %v", string(line), err)
		}
		return out
	}

	var attestNonce [32]byte
	_, _ = rand.Read(attestNonce[:])
	attResp := exchange(map[string]any{
		"v":     confidential.ProtocolVersion,
		"op":    confidential.OpAttest,
		"nonce": base64.StdEncoding.EncodeToString(attestNonce[:]),
	})
	if attResp["ok"] != true {
		t.Fatalf("attest failed: %+v", attResp)
	}
	pubDER, err := base64.StdEncoding.DecodeString(attResp["public_key"].(string))
	if err != nil {
		t.Fatalf("decode pubkey: %v", err)
	}
	parsedPub, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatalf("parse spki: %v", err)
	}
	rsaPub := parsedPub.(*rsa.PublicKey)
	pubHash := sha256.Sum256(pubDER)

	var secret [32]byte
	_, _ = rand.Read(secret[:])
	chalEnv, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, secret[:], []byte(testEnvelopeLabel))
	if err != nil {
		t.Fatalf("encrypt challenge secret: %v", err)
	}
	chalEnvHash := sha256.Sum256(chalEnv)

	binding := confidential.SessionBinding{
		Run:        "offline-run-1",
		Vault:      vault,
		Revision:   rev,
		Lease:      "lease-0001",
		Generation: 1,
		SessionID:  "session-0001",
	}
	chalTranscript := confidential.ChallengeTranscript(confidential.ChallengeParams{
		SessionBinding:        binding,
		RecipientKeyHash:      pubHash,
		ChallengeEnvelopeHash: chalEnvHash,
		AttestNonce:           attestNonce,
	})
	chalTransHash := sha256.Sum256(chalTranscript)
	keys, err := confidential.DeriveSessionKeys(secret, chalTransHash)
	if err != nil {
		t.Fatalf("derive keys: %v", err)
	}

	chalResp := exchange(map[string]any{
		"v":          confidential.ProtocolVersion,
		"op":         confidential.OpChallenge,
		"run":        binding.Run,
		"vault":      binding.Vault,
		"revision":   binding.Revision,
		"lease":      binding.Lease,
		"generation": binding.Generation,
		"session_id": binding.SessionID,
		"envelope":   base64.StdEncoding.EncodeToString(chalEnv),
		"signature":  base64.StdEncoding.EncodeToString(ed25519.Sign(priv, chalTranscript)),
	})
	if chalResp["ok"] != true {
		t.Fatalf("challenge failed: %+v", chalResp)
	}
	gcSlice, _ := base64.StdEncoding.DecodeString(chalResp["guest_challenge"].(string))
	var gc [32]byte
	copy(gc[:], gcSlice)
	gotProof, _ := base64.StdEncoding.DecodeString(chalResp["proof"].(string))
	wantProof := confidential.ComputeProof(keys.ProofKey, chalTransHash, gc)
	if !hmac.Equal(gotProof, wantProof[:]) {
		t.Fatal("proof mismatch")
	}

	vaultEnv, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, vaultKey[:], []byte(testEnvelopeLabel))
	if err != nil {
		t.Fatalf("encrypt vault key: %v", err)
	}
	ctHash := sha256.Sum256(ciphertext)
	openTranscript := confidential.OpenTranscript(confidential.OpenParams{
		SessionBinding:        binding,
		RecipientKeyHash:      pubHash,
		ChallengeEnvelopeHash: chalEnvHash,
		VaultKeyEnvelopeHash:  sha256.Sum256(vaultEnv),
		CiphertextHash:        ctHash,
		CiphertextLen:         uint64(len(ciphertext)),
		GuestChallenge:        gc,
	})
	openResp := exchange(map[string]any{
		"v":                 confidential.ProtocolVersion,
		"op":                confidential.OpOpen,
		"lease":             binding.Lease,
		"session_id":        binding.SessionID,
		"envelope":          base64.StdEncoding.EncodeToString(vaultEnv),
		"ciphertext_len":    len(ciphertext),
		"ciphertext_sha256": hex.EncodeToString(ctHash[:]),
		"chunk":             base64.StdEncoding.EncodeToString(ciphertext),
		"signature":         base64.StdEncoding.EncodeToString(ed25519.Sign(priv, openTranscript)),
	})
	if openResp["ok"] != true || openResp["done"] != true {
		t.Fatalf("open failed: %+v", openResp)
	}
	ackNonceSlice, _ := base64.StdEncoding.DecodeString(openResp["nonce"].(string))
	var ackNonce [12]byte
	copy(ackNonce[:], ackNonceSlice)
	ackCT, _ := base64.StdEncoding.DecodeString(openResp["ciphertext"].(string))
	ackPlain, err := confidential.OpenAESGCM(keys.G2CKey, ackNonce, ackCT, confidential.OpenAckAAD(binding, ctHash))
	if err != nil {
		t.Fatalf("decrypt open ack: %v", err)
	}
	var ackMap map[string]any
	_ = json.Unmarshal(ackPlain, &ackMap)
	nextChalSlice, _ := base64.StdEncoding.DecodeString(ackMap["next_challenge"].(string))
	copy(gc[:], nextChalSlice)

	doOp := func(seq uint64, op, value string) map[string]any {
		var reqNonce [16]byte
		var aeadNonce [12]byte
		_, _ = rand.Read(reqNonce[:])
		_, _ = rand.Read(aeadNonce[:])
		now := time.Now()
		digest := confidential.RequestDigest(op, value)
		gt := confidential.GrantTranscript(confidential.GrantParams{
			SessionBinding:   binding,
			RecipientKeyHash: pubHash,
			Subject:          "u1",
			Operation:        op,
			Seq:              seq,
			RequestDigest:    digest,
			GuestChallenge:   gc,
			RequestNonce:     reqNonce,
			IssuedAtMS:       now.UnixMilli(),
			ExpiresAtMS:      now.Add(confidential.DefaultGrantTTL).UnixMilli(),
		})
		innerBytes, _ := json.Marshal(map[string]any{
			"grant": map[string]any{
				"run":                binding.Run,
				"vault":              binding.Vault,
				"revision":           binding.Revision,
				"lease":              binding.Lease,
				"generation":         binding.Generation,
				"session_id":         binding.SessionID,
				"recipient_key_hash": hex.EncodeToString(pubHash[:]),
				"subject":            "u1",
				"operation":          op,
				"seq":                seq,
				"request_digest":     hex.EncodeToString(digest[:]),
				"guest_challenge":    base64.StdEncoding.EncodeToString(gc[:]),
				"request_nonce":      base64.StdEncoding.EncodeToString(reqNonce[:]),
				"issued_at_ms":       now.UnixMilli(),
				"expires_at_ms":      now.Add(confidential.DefaultGrantTTL).UnixMilli(),
				"signature":          base64.StdEncoding.EncodeToString(ed25519.Sign(priv, gt)),
			},
			"value": value,
		})
		sealed, err := confidential.SealAESGCM(keys.C2GKey, aeadNonce, innerBytes, confidential.RequestAAD(binding, seq))
		if err != nil {
			t.Fatalf("seal request: %v", err)
		}
		resp := exchange(map[string]any{
			"v":          confidential.ProtocolVersion,
			"op":         confidential.OpRequest,
			"lease":      binding.Lease,
			"session_id": binding.SessionID,
			"seq":        seq,
			"nonce":      base64.StdEncoding.EncodeToString(aeadNonce[:]),
			"ciphertext": base64.StdEncoding.EncodeToString(sealed),
		})
		if resp["ok"] != true {
			t.Fatalf("request %s failed: %+v", op, resp)
		}
		rnSlice, _ := base64.StdEncoding.DecodeString(resp["nonce"].(string))
		var rn [12]byte
		copy(rn[:], rnSlice)
		rc, _ := base64.StdEncoding.DecodeString(resp["ciphertext"].(string))
		plain, err := confidential.OpenAESGCM(keys.G2CKey, rn, rc, confidential.ResponseAAD(binding, seq, digest, reqNonce))
		if err != nil {
			t.Fatalf("decrypt response: %v", err)
		}
		var out map[string]any
		_ = json.Unmarshal(plain, &out)
		ncSlice, _ := base64.StdEncoding.DecodeString(out["next_challenge"].(string))
		copy(gc[:], ncSlice)
		return out
	}

	q0, wantBody0 := snapshot.Fixture(vault, rev, 0)
	searchOut := doOp(1, confidential.ActionSearch, q0)
	if searchOut["ok"] != true {
		t.Fatalf("search failed: %+v", searchOut)
	}
	ids := searchOut["ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("expected 1 hit, got %v", ids)
	}
	readOut := doOp(2, confidential.ActionRead, ids[0].(string))
	if readOut["ok"] != true {
		t.Fatalf("read failed: %+v", readOut)
	}
	gotBody, _ := base64.StdEncoding.DecodeString(readOut["body"].(string))
	if !bytes.Equal(gotBody, wantBody0) {
		t.Fatal("exact note bytes mismatch from real guest binary")
	}
}
