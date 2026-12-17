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
	"encoding/binary"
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

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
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
		{"pooled missing issuer", []string{"--pooled"}},
		{"pooled with vault", []string{"--pooled", "--vault", "alpha", "--issuer", issuerHex}},
		{"pooled bad issuer", []string{"--pooled", "--issuer", "abcd"}},
		{"pooled extra arg", []string{"--pooled", "--issuer", issuerHex, "extra"}},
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
		"v":     readerwire.ProtocolVersion,
		"op":    readerwire.OpAttest,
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

	binding := readerwire.SessionBinding{
		Run:        "offline-run-1",
		Vault:      vault,
		Revision:   rev,
		Lease:      "lease-0001",
		Generation: 1,
		SessionID:  "session-0001",
	}
	chalTranscript := readerwire.ChallengeTranscript(readerwire.ChallengeParams{
		SessionBinding:        binding,
		RecipientKeyHash:      pubHash,
		ChallengeEnvelopeHash: chalEnvHash,
		AttestNonce:           attestNonce,
	})
	chalTransHash := sha256.Sum256(chalTranscript)
	keys, err := readerwire.DeriveSessionKeys(secret, chalTransHash)
	if err != nil {
		t.Fatalf("derive keys: %v", err)
	}

	chalResp := exchange(map[string]any{
		"v":          readerwire.ProtocolVersion,
		"op":         readerwire.OpChallenge,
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
	wantProof := readerwire.ComputeProof(keys.ProofKey, chalTransHash, gc)
	if !hmac.Equal(gotProof, wantProof[:]) {
		t.Fatal("proof mismatch")
	}

	vaultEnv, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, vaultKey[:], []byte(testEnvelopeLabel))
	if err != nil {
		t.Fatalf("encrypt vault key: %v", err)
	}
	ctHash := sha256.Sum256(ciphertext)
	openTranscript := readerwire.OpenTranscript(readerwire.OpenParams{
		SessionBinding:        binding,
		RecipientKeyHash:      pubHash,
		ChallengeEnvelopeHash: chalEnvHash,
		VaultKeyEnvelopeHash:  sha256.Sum256(vaultEnv),
		CiphertextHash:        ctHash,
		CiphertextLen:         uint64(len(ciphertext)),
		GuestChallenge:        gc,
	})
	openResp := exchange(map[string]any{
		"v":                 readerwire.ProtocolVersion,
		"op":                readerwire.OpOpen,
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
	ackPlain, err := readerwire.OpenAESGCM(keys.G2CKey, ackNonce, ackCT, readerwire.OpenAckAAD(binding, ctHash))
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
		digest := readerwire.RequestDigest(op, value)
		gt := readerwire.GrantTranscript(readerwire.GrantParams{
			SessionBinding:   binding,
			RecipientKeyHash: pubHash,
			Subject:          "u1",
			Operation:        op,
			Seq:              seq,
			RequestDigest:    digest,
			GuestChallenge:   gc,
			RequestNonce:     reqNonce,
			IssuedAtMS:       now.UnixMilli(),
			ExpiresAtMS:      now.Add(readerwire.DefaultGrantTTL).UnixMilli(),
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
				"expires_at_ms":      now.Add(readerwire.DefaultGrantTTL).UnixMilli(),
				"signature":          base64.StdEncoding.EncodeToString(ed25519.Sign(priv, gt)),
			},
			"value": value,
		})
		sealed, err := readerwire.SealAESGCM(keys.C2GKey, aeadNonce, innerBytes, readerwire.RequestAAD(binding, seq))
		if err != nil {
			t.Fatalf("seal request: %v", err)
		}
		resp := exchange(map[string]any{
			"v":          readerwire.ProtocolVersion,
			"op":         readerwire.OpRequest,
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
		plain, err := readerwire.OpenAESGCM(keys.G2CKey, rn, rc, readerwire.ResponseAAD(binding, seq, digest, reqNonce))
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
	searchOut := doOp(1, readerwire.ActionSearch, q0)
	if searchOut["ok"] != true {
		t.Fatalf("search failed: %+v", searchOut)
	}
	ids := searchOut["ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("expected 1 hit, got %v", ids)
	}
	readOut := doOp(2, readerwire.ActionRead, ids[0].(string))
	if readOut["ok"] != true {
		t.Fatalf("read failed: %+v", readOut)
	}
	gotBody, _ := base64.StdEncoding.DecodeString(readOut["body"].(string))
	if !bytes.Equal(gotBody, wantBody0) {
		t.Fatal("exact note bytes mismatch from real guest binary")
	}
}

func TestCloudguestPooledWithExternalTestRecipientSubprocess(t *testing.T) {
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
			"--pooled",
			"--issuer", hex.EncodeToString(pub),
		}, inR, outW, guestOptions{
			recipientPath: recBin,
			verifyScratch: func(string) error { return nil },
		})
		_ = outW.Close()
		_ = inR.Close()
	}()

	exercisePooledPipeGuest(t, inW, outR, priv, "offline-pooled-run", "alpha", "r1", keyA1, ctA1)

	_ = inW.Close()
	if err := <-errCh; err != nil {
		t.Fatalf("pooled runGuest exited with error: %v", err)
	}
}

func writeTestFrame(t *testing.T, w io.Writer, payload []byte) {
	t.Helper()
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		t.Fatalf("write frame hdr: %v", err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatalf("write frame payload: %v", err)
	}
}

func readTestFrame(t *testing.T, r io.Reader) []byte {
	t.Helper()
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		t.Fatalf("read frame hdr: %v", err)
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		t.Fatalf("read frame body: %v", err)
	}
	return buf
}

func exercisePooledPipeGuest(t *testing.T, w io.Writer, r io.Reader, priv ed25519.PrivateKey, run, vault, rev string, vaultKey snapshot.Key, ciphertext []byte) {
	t.Helper()
	sendJSON := func(msg map[string]any) {
		raw, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("marshal msg: %v", err)
		}
		writeTestFrame(t, w, raw)
	}
	recvJSON := func() map[string]any {
		raw := readTestFrame(t, r)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal reply %q: %v", string(raw), err)
		}
		return out
	}

	hello := recvJSON()
	if hello["ok"] != true || hello["op"] != readerwire.OpHello {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	fpHex := hello["fingerprint"].(string)
	chHex := hello["challenge"].(string)
	fpBytes, err := readerwire.DecodeHex32(fpHex)
	if err != nil {
		t.Fatalf("bad fingerprint: %v", err)
	}
	chBytes, err := readerwire.DecodeHex32(chHex)
	if err != nil {
		t.Fatalf("bad challenge: %v", err)
	}

	var attestNonce [32]byte
	_, _ = rand.Read(attestNonce[:])
	binding := readerwire.SessionBinding{
		Run:        run,
		Vault:      vault,
		Revision:   rev,
		Lease:      "lease-pooled-1",
		Generation: 1,
		SessionID:  "session-pooled-1",
	}
	assignTr := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
		SessionBinding:      binding,
		RecipientKeyHash:    fpBytes,
		AssignmentChallenge: chBytes,
		AttestNonce:         attestNonce,
	})
	sendJSON(map[string]any{
		"v":            readerwire.PooledProtocolVersion,
		"op":           readerwire.OpAssign,
		"run":          binding.Run,
		"vault":        binding.Vault,
		"revision":     binding.Revision,
		"lease":        binding.Lease,
		"generation":   binding.Generation,
		"session_id":   binding.SessionID,
		"fingerprint":  fpHex,
		"challenge":    chHex,
		"attest_nonce": base64.StdEncoding.EncodeToString(attestNonce[:]),
		"signature":    base64.StdEncoding.EncodeToString(ed25519.Sign(priv, assignTr)),
	})
	assignResp := recvJSON()
	if assignResp["ok"] != true {
		t.Fatalf("assign failed: %+v", assignResp)
	}
	pubDER, _ := base64.StdEncoding.DecodeString(assignResp["public_key"].(string))
	if sha256.Sum256(pubDER) != fpBytes {
		t.Fatal("assign public_key hash mismatch with hello fingerprint")
	}
	docBytes, _ := base64.StdEncoding.DecodeString(assignResp["document"].(string))
	var docMap map[string]any
	_ = json.Unmarshal(docBytes, &docMap)
	modelKey, err := readerwire.DecodeBase64Exact(assignResp["model_public_key"].(string), ed25519.PublicKeySize)
	if err != nil {
		t.Fatal(err)
	}
	attestNonce = readerwire.ModelAttestNonceV2(assignTr, modelKey)
	if docMap["nonce"] != base64.StdEncoding.EncodeToString(attestNonce[:]) {
		t.Fatal("attestation did not bind model key and assignment")
	}
	if docMap["run"] != run || docMap["vault"] != vault || docMap["pcr16_locked"] != true {
		t.Fatalf("test attestation did not bind run/vault/pcr16: %+v", docMap)
	}
	parsedPub, _ := x509.ParsePKIXPublicKey(pubDER)
	rsaPub := parsedPub.(*rsa.PublicKey)

	var secret [32]byte
	_, _ = rand.Read(secret[:])
	chalEnv, _ := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, secret[:], []byte(testEnvelopeLabel))
	chalEnvHash := sha256.Sum256(chalEnv)
	chalTr := readerwire.ChallengeTranscriptV2(readerwire.ChallengeParamsV2{
		SessionBinding:        binding,
		RecipientKeyHash:      fpBytes,
		AssignmentChallenge:   chBytes,
		AttestNonce:           attestNonce,
		ChallengeEnvelopeHash: chalEnvHash,
	})
	chalTransHash := sha256.Sum256(chalTr)
	keys, err := readerwire.DerivePooledSessionKeys(secret, chalTransHash)
	if err != nil {
		t.Fatalf("derive pooled keys: %v", err)
	}
	sendJSON(map[string]any{
		"v":          readerwire.PooledProtocolVersion,
		"op":         readerwire.OpChallenge,
		"lease":      binding.Lease,
		"session_id": binding.SessionID,
		"envelope":   base64.StdEncoding.EncodeToString(chalEnv),
		"signature":  base64.StdEncoding.EncodeToString(ed25519.Sign(priv, chalTr)),
	})
	chalResp := recvJSON()
	if chalResp["ok"] != true {
		t.Fatalf("challenge failed: %+v", chalResp)
	}
	hsSlice, _ := base64.StdEncoding.DecodeString(chalResp["guest_challenge"].(string))
	var hsNonce [32]byte
	copy(hsNonce[:], hsSlice)
	gotProof, _ := base64.StdEncoding.DecodeString(chalResp["proof"].(string))
	wantProof := readerwire.ComputeProofV2(keys.ProofKey, chalTransHash, hsNonce)
	if !hmac.Equal(gotProof, wantProof[:]) {
		t.Fatal("pooled proof mismatch")
	}

	vaultEnv, _ := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, vaultKey[:], []byte(testEnvelopeLabel))
	ctHash := sha256.Sum256(ciphertext)
	openTr := readerwire.OpenTranscriptV2(readerwire.OpenParamsV2{
		SessionBinding:        binding,
		RecipientKeyHash:      fpBytes,
		AssignmentChallenge:   chBytes,
		ChallengeEnvelopeHash: chalEnvHash,
		VaultKeyEnvelopeHash:  sha256.Sum256(vaultEnv),
		CiphertextHash:        ctHash,
		CiphertextLen:         uint64(len(ciphertext)),
		HandshakeNonce:        hsNonce,
	})
	openDone := make(chan struct{})
	go func() {
		defer close(openDone)
		sendJSON(map[string]any{
			"v":                 readerwire.PooledProtocolVersion,
			"op":                readerwire.OpOpen,
			"lease":             binding.Lease,
			"session_id":        binding.SessionID,
			"envelope":          base64.StdEncoding.EncodeToString(vaultEnv),
			"ciphertext_len":    len(ciphertext),
			"ciphertext_sha256": hex.EncodeToString(ctHash[:]),
			"signature":         base64.StdEncoding.EncodeToString(ed25519.Sign(priv, openTr)),
		})
		writeTestFrame(t, w, ciphertext)
	}()
	openResp := recvJSON()
	<-openDone
	if openResp["ok"] != true || openResp["done"] != true {
		t.Fatalf("pooled open failed: %+v", openResp)
	}
	ackCT, _ := base64.StdEncoding.DecodeString(openResp["ciphertext"].(string))
	ackPlain, err := readerwire.OpenAESGCM(
		keys.G2CKey,
		readerwire.DeriveDirectionalNonceV2(keys.G2CIV, 0x02, 0),
		ackCT,
		readerwire.OpenAckAADV2(binding, ctHash, hsNonce),
	)
	if err != nil {
		t.Fatalf("decrypt open ack: %v", err)
	}
	var ackMap map[string]any
	_ = json.Unmarshal(ackPlain, &ackMap)
	snSlice, _ := base64.StdEncoding.DecodeString(ackMap["session_nonce"].(string))
	var sessionNonce [32]byte
	copy(sessionNonce[:], snSlice)

	doOp := func(seq uint64, op, value string) map[string]any {
		var reqNonce [16]byte
		_, _ = rand.Read(reqNonce[:])
		now := time.Now()
		digest := readerwire.RequestDigestV2(op, value)
		gt := readerwire.GrantTranscriptV2(readerwire.GrantParamsV2{
			SessionBinding:   binding,
			RecipientKeyHash: fpBytes,
			Subject:          "u1",
			Operation:        op,
			Seq:              seq,
			RequestDigest:    digest,
			SessionNonce:     sessionNonce,
			RequestNonce:     reqNonce,
			IssuedAtMS:       now.UnixMilli(),
			ExpiresAtMS:      now.Add(readerwire.DefaultGrantTTL).UnixMilli(),
		})
		innerBytes, _ := json.Marshal(map[string]any{
			"grant": map[string]any{
				"run":                binding.Run,
				"vault":              binding.Vault,
				"revision":           binding.Revision,
				"lease":              binding.Lease,
				"generation":         binding.Generation,
				"session_id":         binding.SessionID,
				"recipient_key_hash": fpHex,
				"subject":            "u1",
				"operation":          op,
				"seq":                seq,
				"request_digest":     hex.EncodeToString(digest[:]),
				"session_nonce":      base64.StdEncoding.EncodeToString(sessionNonce[:]),
				"request_nonce":      base64.StdEncoding.EncodeToString(reqNonce[:]),
				"issued_at_ms":       now.UnixMilli(),
				"expires_at_ms":      now.Add(readerwire.DefaultGrantTTL).UnixMilli(),
				"signature":          base64.StdEncoding.EncodeToString(ed25519.Sign(priv, gt)),
			},
			"value": value,
		})
		sealed, err := readerwire.SealAESGCM(
			keys.C2GKey,
			readerwire.DeriveDirectionalNonceV2(keys.C2GIV, 0x01, seq),
			innerBytes,
			readerwire.RequestAADV2(binding, seq),
		)
		if err != nil {
			t.Fatalf("seal req: %v", err)
		}
		sendJSON(map[string]any{
			"v":          readerwire.PooledProtocolVersion,
			"op":         readerwire.OpRequest,
			"lease":      binding.Lease,
			"session_id": binding.SessionID,
			"seq":        seq,
			"ciphertext": base64.StdEncoding.EncodeToString(sealed),
		})
		resp := recvJSON()
		if resp["ok"] != true {
			t.Fatalf("request %s failed: %+v", op, resp)
		}
		rc, _ := base64.StdEncoding.DecodeString(resp["ciphertext"].(string))
		plain, err := readerwire.OpenAESGCM(
			keys.G2CKey,
			readerwire.DeriveDirectionalNonceV2(keys.G2CIV, 0x02, seq),
			rc,
			readerwire.ResponseAADV2(binding, seq, digest, reqNonce),
		)
		if err != nil {
			t.Fatalf("decrypt resp: %v", err)
		}
		var out map[string]any
		_ = json.Unmarshal(plain, &out)
		return out
	}

	q0, wantBody0 := snapshot.Fixture(vault, rev, 0)
	searchOut := doOp(1, readerwire.ActionSearch, q0)
	if searchOut["ok"] != true {
		t.Fatalf("search failed: %+v", searchOut)
	}
	ids := searchOut["ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("expected 1 hit, got %v", ids)
	}
	readOut := doOp(2, readerwire.ActionRead, ids[0].(string))
	if readOut["ok"] != true {
		t.Fatalf("read failed: %+v", readOut)
	}
	gotBody, _ := base64.StdEncoding.DecodeString(readOut["body"].(string))
	if !bytes.Equal(gotBody, wantBody0) {
		t.Fatal("exact note bytes mismatch from pooled guest")
	}
}
