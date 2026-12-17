package confidential

import (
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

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
		tmpDir, err := os.MkdirTemp("", "cloudproto-conf-cli-*")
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

const testEnvelopeLabel = "rhizome-cloudproto-test-envelope-v1"

type fakeRecipient struct {
	key        *rsa.PrivateKey
	pubDER     []byte
	attestHits atomic.Int32
	unwrapHits atomic.Int32
	closed     atomic.Bool
}

func newFakeRecipient(t *testing.T) *fakeRecipient {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal spki: %v", err)
	}
	return &fakeRecipient{key: key, pubDER: pubDER}
}

func (f *fakeRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	f.attestHits.Add(1)
	doc, _ := json.Marshal(map[string]any{
		"test_only":  true,
		"nonce":      base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key": base64.StdEncoding.EncodeToString(f.pubDER),
	})
	return doc, bytes.Clone(f.pubDER), nil
}

func (f *fakeRecipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	f.unwrapHits.Add(1)
	var out [32]byte
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, f.key, envelope, []byte(testEnvelopeLabel))
	if err != nil || len(plain) != 32 {
		return out, ErrRecipientProtocol
	}
	copy(out[:], plain)
	return out, nil
}

func (f *fakeRecipient) Close() error {
	f.closed.Store(true)
	return nil
}

func (f *fakeRecipient) wrap(t *testing.T, secret [32]byte) []byte {
	t.Helper()
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &f.key.PublicKey, secret[:], []byte(testEnvelopeLabel))
	if err != nil {
		t.Fatalf("encrypt oaep: %v", err)
	}
	return ct
}

type testClient struct {
	t            *testing.T
	priv         ed25519.PrivateKey
	pub          ed25519.PublicKey
	binding      readerwire.SessionBinding
	recipient    *fakeRecipient
	attestNonce  [32]byte
	pubHash      [32]byte
	chalEnvHash  [32]byte
	chalTransH   [32]byte
	keys         readerwire.SessionKeys
	nextChal     [32]byte
	seq          uint64
	ctrlSeq      uint64
	nowFn        func() time.Time
	capturedWire [][]byte
}

func newTestClient(t *testing.T, priv ed25519.PrivateKey, rec *fakeRecipient, vault, rev, run string, gen uint64, nowFn func() time.Time) *testClient {
	t.Helper()
	var leaseRaw [16]byte
	var sessRaw [32]byte
	_, _ = rand.Read(leaseRaw[:])
	_, _ = rand.Read(sessRaw[:])
	return &testClient{
		t:         t,
		priv:      priv,
		pub:       priv.Public().(ed25519.PublicKey),
		recipient: rec,
		binding: readerwire.SessionBinding{
			Run:        run,
			Vault:      vault,
			Revision:   rev,
			Lease:      hex.EncodeToString(leaseRaw[:]),
			Generation: gen,
			SessionID:  hex.EncodeToString(sessRaw[:]),
		},
		nowFn: nowFn,
	}
}

func (c *testClient) send(g *Guest, req any) []byte {
	c.t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		c.t.Fatalf("marshal request: %v", err)
	}
	c.capturedWire = append(c.capturedWire, bytes.Clone(raw))
	resp, err := g.HandleLine(context.Background(), raw)
	if err != nil {
		c.t.Fatalf("HandleLine error: %v", err)
	}
	c.capturedWire = append(c.capturedWire, bytes.Clone(resp))
	return resp
}

func (c *testClient) attest(g *Guest) attestResponse {
	c.t.Helper()
	var nonce [32]byte
	_, _ = rand.Read(nonce[:])
	raw := c.send(g, attestRequest{
		Version: readerwire.ProtocolVersion,
		Op:      readerwire.OpAttest,
		Nonce:   base64.StdEncoding.EncodeToString(nonce[:]),
	})
	var resp attestResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal attest resp: %v", err)
	}
	if resp.OK {
		c.attestNonce = nonce
		pubBytes, err := base64.StdEncoding.DecodeString(resp.PublicKey)
		if err != nil {
			c.t.Fatalf("decode pubkey: %v", err)
		}
		c.pubHash = sha256.Sum256(pubBytes)
	}
	return resp
}

func (c *testClient) challenge(g *Guest) challengeResponse {
	c.t.Helper()
	var secret [32]byte
	_, _ = rand.Read(secret[:])
	env := c.recipient.wrap(c.t, secret)
	chalEnvHash := sha256.Sum256(env)
	transcript := readerwire.ChallengeTranscript(readerwire.ChallengeParams{
		SessionBinding:        c.binding,
		RecipientKeyHash:      c.pubHash,
		ChallengeEnvelopeHash: chalEnvHash,
		AttestNonce:           c.attestNonce,
	})
	chalTransH := sha256.Sum256(transcript)
	keys, err := readerwire.DeriveSessionKeys(secret, chalTransH)
	if err != nil {
		c.t.Fatalf("derive keys: %v", err)
	}
	sig := ed25519.Sign(c.priv, transcript)

	raw := c.send(g, challengeRequest{
		Version:    readerwire.ProtocolVersion,
		Op:         readerwire.OpChallenge,
		Run:        c.binding.Run,
		Vault:      c.binding.Vault,
		Revision:   c.binding.Revision,
		Lease:      c.binding.Lease,
		Generation: c.binding.Generation,
		SessionID:  c.binding.SessionID,
		Envelope:   base64.StdEncoding.EncodeToString(env),
		Signature:  base64.StdEncoding.EncodeToString(sig),
	})
	var resp challengeResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal challenge resp: %v", err)
	}
	if resp.OK {
		c.chalEnvHash = chalEnvHash
		c.chalTransH = chalTransH
		c.keys = keys
		gc, err := base64.StdEncoding.DecodeString(resp.GuestChallenge)
		if err != nil || len(gc) != 32 {
			c.t.Fatalf("bad guest_challenge")
		}
		copy(c.nextChal[:], gc)
		gotProof, err := base64.StdEncoding.DecodeString(resp.Proof)
		if err != nil {
			c.t.Fatalf("bad proof b64: %v", err)
		}
		wantProof := readerwire.ComputeProof(c.keys.ProofKey, c.chalTransH, c.nextChal)
		if !hmac.Equal(gotProof, wantProof[:]) {
			c.t.Fatalf("proof mismatch")
		}
	}
	return resp
}

func (c *testClient) open(g *Guest, vaultKey snapshot.Key, ciphertext []byte, chunkSize int) openResponse {
	c.t.Helper()
	if chunkSize <= 0 {
		chunkSize = readerwire.DefaultChunkBytes
	}
	vaultEnv := c.recipient.wrap(c.t, [32]byte(vaultKey))
	vaultEnvHash := sha256.Sum256(vaultEnv)
	ctHash := sha256.Sum256(ciphertext)
	transcript := readerwire.OpenTranscript(readerwire.OpenParams{
		SessionBinding:        c.binding,
		RecipientKeyHash:      c.pubHash,
		ChallengeEnvelopeHash: c.chalEnvHash,
		VaultKeyEnvelopeHash:  vaultEnvHash,
		CiphertextHash:        ctHash,
		CiphertextLen:         uint64(len(ciphertext)),
		GuestChallenge:        c.nextChal,
	})
	sig := ed25519.Sign(c.priv, transcript)

	firstLen := min(len(ciphertext), chunkSize)
	raw := c.send(g, openRequest{
		Version:          readerwire.ProtocolVersion,
		Op:               readerwire.OpOpen,
		Lease:            c.binding.Lease,
		SessionID:        c.binding.SessionID,
		Envelope:         base64.StdEncoding.EncodeToString(vaultEnv),
		CiphertextLen:    uint64(len(ciphertext)),
		CiphertextSHA256: hex.EncodeToString(ctHash[:]),
		Chunk:            base64.StdEncoding.EncodeToString(ciphertext[:firstLen]),
		Signature:        base64.StdEncoding.EncodeToString(sig),
	})
	var resp openResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal open resp: %v", err)
	}
	if !resp.OK {
		return resp
	}
	offset := firstLen
	for !resp.Done {
		end := min(offset+chunkSize, len(ciphertext))
		raw = c.send(g, openChunkRequest{
			Version:   readerwire.ProtocolVersion,
			Op:        readerwire.OpOpenChunk,
			Lease:     c.binding.Lease,
			SessionID: c.binding.SessionID,
			Offset:    uint64(offset),
			Chunk:     base64.StdEncoding.EncodeToString(ciphertext[offset:end]),
		})
		resp = openResponse{}
		if err := json.Unmarshal(raw, &resp); err != nil {
			c.t.Fatalf("unmarshal open_chunk resp: %v", err)
		}
		if !resp.OK {
			return resp
		}
		offset = end
	}

	nonceSlice, err := readerwire.DecodeBase64Exact(resp.Nonce, 12)
	if err != nil {
		c.t.Fatalf("bad open ack nonce: %v", err)
	}
	var nonce [12]byte
	copy(nonce[:], nonceSlice)
	sealed, err := readerwire.DecodeBase64Strict(resp.Ciphertext, 64<<10)
	if err != nil {
		c.t.Fatalf("bad open ack ct: %v", err)
	}
	plain, err := readerwire.OpenAESGCM(c.keys.G2CKey, nonce, sealed, readerwire.OpenAckAAD(c.binding, ctHash))
	if err != nil {
		c.t.Fatalf("decrypt open ack: %v", err)
	}
	var ack openAckPlaintext
	if err := json.Unmarshal(plain, &ack); err != nil {
		c.t.Fatalf("unmarshal open ack: %v", err)
	}
	nc, err := readerwire.DecodeBase64Exact(ack.NextChallenge, 32)
	if err != nil {
		c.t.Fatalf("bad next challenge: %v", err)
	}
	copy(c.nextChal[:], nc)
	return resp
}

func (c *testClient) buildSignedRequest(subject, op, value string, seq uint64, challenge [32]byte, issuedAt, expiresAt time.Time) (encryptedRequest, [32]byte, [16]byte) {
	c.t.Helper()
	var reqNonce [16]byte
	_, _ = rand.Read(reqNonce[:])
	digest := readerwire.RequestDigest(op, value)
	transcript := readerwire.GrantTranscript(readerwire.GrantParams{
		SessionBinding:   c.binding,
		RecipientKeyHash: c.pubHash,
		Subject:          subject,
		Operation:        op,
		Seq:              seq,
		RequestDigest:    digest,
		GuestChallenge:   challenge,
		RequestNonce:     reqNonce,
		IssuedAtMS:       issuedAt.UnixMilli(),
		ExpiresAtMS:      expiresAt.UnixMilli(),
	})
	sig := ed25519.Sign(c.priv, transcript)
	inner := innerRequestPlaintext{
		Grant: wireGrant{
			Run:              c.binding.Run,
			Vault:            c.binding.Vault,
			Revision:         c.binding.Revision,
			Lease:            c.binding.Lease,
			Generation:       c.binding.Generation,
			SessionID:        c.binding.SessionID,
			RecipientKeyHash: hex.EncodeToString(c.pubHash[:]),
			Subject:          subject,
			Operation:        op,
			Seq:              seq,
			RequestDigest:    hex.EncodeToString(digest[:]),
			GuestChallenge:   base64.StdEncoding.EncodeToString(challenge[:]),
			RequestNonce:     base64.StdEncoding.EncodeToString(reqNonce[:]),
			IssuedAtMS:       issuedAt.UnixMilli(),
			ExpiresAtMS:      expiresAt.UnixMilli(),
			Signature:        base64.StdEncoding.EncodeToString(sig),
		},
		Value: value,
	}
	innerBytes, err := json.Marshal(inner)
	if err != nil {
		c.t.Fatalf("marshal inner req: %v", err)
	}
	var aeadNonce [12]byte
	_, _ = rand.Read(aeadNonce[:])
	sealed, err := readerwire.SealAESGCM(c.keys.C2GKey, aeadNonce, innerBytes, readerwire.RequestAAD(c.binding, seq))
	if err != nil {
		c.t.Fatalf("seal req: %v", err)
	}
	return encryptedRequest{
		Version:    readerwire.ProtocolVersion,
		Op:         readerwire.OpRequest,
		Lease:      c.binding.Lease,
		SessionID:  c.binding.SessionID,
		Seq:        seq,
		Nonce:      base64.StdEncoding.EncodeToString(aeadNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	}, digest, reqNonce
}

func (c *testClient) doRequest(g *Guest, subject, op, value string) (encryptedResponse, innerReplyPlaintext) {
	c.t.Helper()
	c.seq++
	now := c.nowFn()
	wireReq, digest, reqNonce := c.buildSignedRequest(subject, op, value, c.seq, c.nextChal, now, now.Add(readerwire.DefaultGrantTTL))
	raw := c.send(g, wireReq)
	var resp encryptedResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal req resp: %v", err)
	}
	if !resp.OK {
		return resp, innerReplyPlaintext{}
	}
	nonceSlice, err := readerwire.DecodeBase64Exact(resp.Nonce, 12)
	if err != nil {
		c.t.Fatalf("bad resp nonce: %v", err)
	}
	var nonce [12]byte
	copy(nonce[:], nonceSlice)
	sealed, err := readerwire.DecodeBase64Strict(resp.Ciphertext, readerwire.MaxLineBytes)
	if err != nil {
		c.t.Fatalf("bad resp ct: %v", err)
	}
	plain, err := readerwire.OpenAESGCM(c.keys.G2CKey, nonce, sealed, readerwire.ResponseAAD(c.binding, c.seq, digest, reqNonce))
	if err != nil {
		c.t.Fatalf("decrypt resp: %v", err)
	}
	var inner innerReplyPlaintext
	if err := json.Unmarshal(plain, &inner); err != nil {
		c.t.Fatalf("unmarshal inner resp: %v", err)
	}
	nc, err := readerwire.DecodeBase64Exact(inner.NextChallenge, 32)
	if err != nil {
		c.t.Fatalf("bad next challenge: %v", err)
	}
	copy(c.nextChal[:], nc)
	return resp, inner
}

func allowScratch(string) error { return nil }

func TestGuestEndToEndSearchReadChunkedAndCanaryIsolation(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 16)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}
	_, _, err = snapshot.Build(context.Background(), cli, "beta", "r1", 4)
	if err != nil {
		t.Fatalf("build beta/r1: %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519: %v", err)
	}
	now := time.Unix(1700000000, 0)

	for _, chunkSize := range []int{readerwire.DefaultChunkBytes, 16384} {
		name := "single_chunk"
		if chunkSize < len(ctA1) {
			name = "multi_chunk"
		}
		t.Run(name, func(t *testing.T) {
			rec := newFakeRecipient(t)
			g, err := NewGuest(GuestConfig{
				Vault:         "alpha",
				Issuer:        pub,
				Recipient:     rec,
				TmpDir:        tmp,
				VerifyScratch: allowScratch,
				Now:           func() time.Time { return now },
				MaxChunkBytes: chunkSize,
			})
			if err != nil {
				t.Fatalf("NewGuest: %v", err)
			}
			defer func() { _ = g.Close() }()

			client := newTestClient(t, priv, rec, "alpha", "r1", "run-1", 1, func() time.Time { return now })
			if resp := client.attest(g); !resp.OK {
				t.Fatalf("attest failed: %+v", resp)
			}
			if resp := client.challenge(g); !resp.OK {
				t.Fatalf("challenge failed: %+v", resp)
			}
			if resp := client.open(g, keyA1, ctA1, chunkSize); !resp.OK || !resp.Done {
				t.Fatalf("open failed: %+v", resp)
			}
			if !rec.closed.Load() {
				t.Fatalf("expected recipient helper to be closed after open")
			}

			q0, wantBody0 := snapshot.Fixture("alpha", "r1", 0)
			q7, wantBody7 := snapshot.Fixture("alpha", "r1", 7)
			betaQ0, _ := snapshot.Fixture("beta", "r1", 0)

			_, searchResp := client.doRequest(g, "u1", readerwire.ActionSearch, q0)
			if !searchResp.OK || searchResp.Revision != "r1" || len(searchResp.IDs) != 1 {
				t.Fatalf("unexpected search response: %+v", searchResp)
			}
			_, readResp := client.doRequest(g, "u1", readerwire.ActionRead, searchResp.IDs[0])
			if !readResp.OK || readResp.Revision != "r1" {
				t.Fatalf("unexpected read response: %+v", readResp)
			}
			gotBody, err := base64.StdEncoding.DecodeString(readResp.Body)
			if err != nil || !bytes.Equal(gotBody, wantBody0) {
				t.Fatalf("exact body mismatch for note 0")
			}

			_, search7 := client.doRequest(g, "u2", readerwire.ActionSearch, q7)
			if !search7.OK || len(search7.IDs) != 1 {
				t.Fatalf("search note 7 failed: %+v", search7)
			}
			_, read7 := client.doRequest(g, "u2", readerwire.ActionRead, search7.IDs[0])
			got7, err := base64.StdEncoding.DecodeString(read7.Body)
			if err != nil || !bytes.Equal(got7, wantBody7) {
				t.Fatalf("exact body mismatch for note 7")
			}

			_, multiResp := client.doRequest(g, "u1", readerwire.ActionSearch, "Sentinel")
			if !multiResp.OK || len(multiResp.IDs) != 16 {
				t.Fatalf("expected 16 multi-hit results, got %+v", multiResp)
			}

			_, crossResp := client.doRequest(g, "u1", readerwire.ActionSearch, betaQ0)
			if !crossResp.OK || len(crossResp.IDs) != 0 {
				t.Fatalf("expected 0 hits for beta sentinel in alpha, got %+v", crossResp)
			}

			for i, frame := range client.capturedWire {
				for _, canary := range []string{q0, q7, betaQ0, "Synthetic Note 00000", searchResp.IDs[0], `"u1"`, `"u2"`} {
					if bytes.Contains(frame, []byte(canary)) {
						t.Fatalf("wire frame %d leaked canary %q", i, canary)
					}
				}
			}
		})
	}
}

func TestGuestRejectsTamperingSwapReplayExpiredDuplicateAndStaleHandle(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 8)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}
	_, ctA2, err := snapshot.Build(context.Background(), cli, "alpha", "r2", 8)
	if err != nil {
		t.Fatalf("build alpha/r2: %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519: %v", err)
	}
	_, wrongPriv, _ := ed25519.GenerateKey(rand.Reader)

	t.Run("bad signature blocks recipient unwrap", func(t *testing.T) {
		rec := newFakeRecipient(t)
		g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: tmp, VerifyScratch: allowScratch})
		defer func() { _ = g.Close() }()

		client := newTestClient(t, wrongPriv, rec, "alpha", "r1", "run-1", 1, time.Now)
		if resp := client.attest(g); !resp.OK {
			t.Fatalf("attest failed: %+v", resp)
		}
		if resp := client.challenge(g); resp.OK || resp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("expected unauthorized challenge, got %+v", resp)
		}
		if rec.unwrapHits.Load() != 0 {
			t.Fatalf("recipient Unwrap called before signature check: %d", rec.unwrapHits.Load())
		}
	})

	t.Run("wrong pinned vault rejected before unwrap", func(t *testing.T) {
		rec := newFakeRecipient(t)
		g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: tmp, VerifyScratch: allowScratch})
		defer func() { _ = g.Close() }()

		client := newTestClient(t, priv, rec, "beta", "r1", "run-1", 1, time.Now)
		if resp := client.attest(g); !resp.OK {
			t.Fatalf("attest failed: %+v", resp)
		}
		if resp := client.challenge(g); resp.OK || resp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("expected unauthorized for wrong vault, got %+v", resp)
		}
		if rec.unwrapHits.Load() != 0 {
			t.Fatalf("recipient Unwrap called for wrong vault")
		}
	})

	t.Run("tampered open envelope rejected before unwrap", func(t *testing.T) {
		rec := newFakeRecipient(t)
		g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: tmp, VerifyScratch: allowScratch})
		defer func() { _ = g.Close() }()

		client := newTestClient(t, priv, rec, "alpha", "r1", "run-1", 1, time.Now)
		_ = client.attest(g)
		_ = client.challenge(g)
		unwrapsBeforeOpen := rec.unwrapHits.Load()

		vaultEnv := rec.wrap(t, [32]byte(keyA1))
		tamperedEnv := bytes.Clone(vaultEnv)
		tamperedEnv[0] ^= 0xff
		ctHash := sha256.Sum256(ctA1)
		transcript := readerwire.OpenTranscript(readerwire.OpenParams{
			SessionBinding:        client.binding,
			RecipientKeyHash:      client.pubHash,
			ChallengeEnvelopeHash: client.chalEnvHash,
			VaultKeyEnvelopeHash:  sha256.Sum256(vaultEnv),
			CiphertextHash:        ctHash,
			CiphertextLen:         uint64(len(ctA1)),
			GuestChallenge:        client.nextChal,
		})
		sig := ed25519.Sign(priv, transcript)

		raw := client.send(g, openRequest{
			Version:          readerwire.ProtocolVersion,
			Op:               readerwire.OpOpen,
			Lease:            client.binding.Lease,
			SessionID:        client.binding.SessionID,
			Envelope:         base64.StdEncoding.EncodeToString(tamperedEnv),
			CiphertextLen:    uint64(len(ctA1)),
			CiphertextSHA256: hex.EncodeToString(ctHash[:]),
			Chunk:            base64.StdEncoding.EncodeToString(ctA1),
			Signature:        base64.StdEncoding.EncodeToString(sig),
		})
		var resp openResponse
		_ = json.Unmarshal(raw, &resp)
		if resp.OK || resp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("expected unauthorized on tampered open envelope, got %+v", resp)
		}
		if rec.unwrapHits.Load() != unwrapsBeforeOpen {
			t.Fatalf("recipient Unwrap called on tampered open envelope")
		}
	})

	t.Run("swapped revision ciphertext rejected", func(t *testing.T) {
		rec := newFakeRecipient(t)
		g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: tmp, VerifyScratch: allowScratch})
		defer func() { _ = g.Close() }()

		client := newTestClient(t, priv, rec, "alpha", "r1", "run-1", 1, time.Now)
		_ = client.attest(g)
		_ = client.challenge(g)
		if resp := client.open(g, keyA1, ctA2, readerwire.DefaultChunkBytes); resp.OK || resp.Code != readerwire.CodeSnapshotError {
			t.Fatalf("expected snapshot_error for swapped revision ciphertext, got %+v", resp)
		}
	})

	t.Run("scratch verification failure blocks open before unwrap", func(t *testing.T) {
		rec := newFakeRecipient(t)
		g, _ := NewGuest(GuestConfig{
			Vault:         "alpha",
			Issuer:        pub,
			Recipient:     rec,
			TmpDir:        tmp,
			VerifyScratch: func(string) error { return ErrSwapEnabled },
		})
		defer func() { _ = g.Close() }()

		client := newTestClient(t, priv, rec, "alpha", "r1", "run-1", 1, time.Now)
		_ = client.attest(g)
		_ = client.challenge(g)
		unwrapsBeforeOpen := rec.unwrapHits.Load()
		if resp := client.open(g, keyA1, ctA1, readerwire.DefaultChunkBytes); resp.OK || resp.Code != readerwire.CodeScratchError {
			t.Fatalf("expected scratch_error, got %+v", resp)
		}
		if rec.unwrapHits.Load() != unwrapsBeforeOpen {
			t.Fatalf("recipient Unwrap called despite scratch verification failure")
		}
	})

	t.Run("duplicate registrations, replay with reset clock, expired grants, and stale handles", func(t *testing.T) {
		clockNow := time.Unix(1700000000, 0)
		var clockMu sync.Mutex
		getNow := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return clockNow
		}
		setNow := func(v time.Time) {
			clockMu.Lock()
			clockNow = v
			clockMu.Unlock()
		}

		rec1 := newFakeRecipient(t)
		g1, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec1, TmpDir: tmp, VerifyScratch: allowScratch, Now: getNow})
		defer func() { _ = g1.Close() }()

		client := newTestClient(t, priv, rec1, "alpha", "r1", "run-1", 1, getNow)
		if resp := client.attest(g1); !resp.OK {
			t.Fatalf("attest failed")
		}
		if dup := client.attest(g1); dup.OK || dup.Code != readerwire.CodeInvalidState {
			t.Fatalf("duplicate attest not rejected: %+v", dup)
		}
		if resp := client.challenge(g1); !resp.OK {
			t.Fatalf("challenge failed")
		}
		if dup := client.challenge(g1); dup.OK || dup.Code != readerwire.CodeInvalidState {
			t.Fatalf("duplicate challenge not rejected: %+v", dup)
		}
		if resp := client.open(g1, keyA1, ctA1, readerwire.DefaultChunkBytes); !resp.OK {
			t.Fatalf("open failed: %+v", resp)
		}
		if dup := client.open(g1, keyA1, ctA1, readerwire.DefaultChunkBytes); dup.OK || dup.Code != readerwire.CodeInvalidState {
			t.Fatalf("duplicate open not rejected: %+v", dup)
		}

		q0, _ := snapshot.Fixture("alpha", "r1", 0)
		capturedChallenge := client.nextChal
		client.seq++
		firstReq, digest1, reqNonce1 := client.buildSignedRequest("u1", readerwire.ActionSearch, q0, client.seq, capturedChallenge, getNow(), getNow().Add(readerwire.DefaultGrantTTL))
		raw1 := client.send(g1, firstReq)
		var resp1 encryptedResponse
		_ = json.Unmarshal(raw1, &resp1)
		if !resp1.OK {
			t.Fatalf("first request failed: %+v", resp1)
		}
		nonce1, _ := readerwire.DecodeBase64Exact(resp1.Nonce, 12)
		var n1 [12]byte
		copy(n1[:], nonce1)
		ct1, _ := readerwire.DecodeBase64Strict(resp1.Ciphertext, readerwire.MaxLineBytes)
		plain1, err := readerwire.OpenAESGCM(client.keys.G2CKey, n1, ct1, readerwire.ResponseAAD(client.binding, client.seq, digest1, reqNonce1))
		if err != nil {
			t.Fatalf("open resp1: %v", err)
		}
		var inner1 innerReplyPlaintext
		_ = json.Unmarshal(plain1, &inner1)
		if !inner1.OK || len(inner1.IDs) != 1 {
			t.Fatalf("unexpected inner1: %+v", inner1)
		}
		handleFromGuest1 := inner1.IDs[0]
		nc1, _ := readerwire.DecodeBase64Exact(inner1.NextChallenge, 32)
		copy(client.nextChal[:], nc1)

		setNow(clockNow.Add(-24 * time.Hour))
		rawReplay := client.send(g1, firstReq)
		var replayResp encryptedResponse
		_ = json.Unmarshal(rawReplay, &replayResp)
		if replayResp.OK || replayResp.Code != readerwire.CodeReplay {
			t.Fatalf("expected replay rejection after clock reset, got %+v", replayResp)
		}

		staleChalReq, _, _ := client.buildSignedRequest("u1", readerwire.ActionSearch, q0, client.seq+1, capturedChallenge, getNow(), getNow().Add(readerwire.DefaultGrantTTL))
		rawStaleChal := client.send(g1, staleChalReq)
		var staleChalResp encryptedResponse
		_ = json.Unmarshal(rawStaleChal, &staleChalResp)
		if staleChalResp.OK || staleChalResp.Code != readerwire.CodeReplay {
			t.Fatalf("expected replay rejection for stale guest_challenge, got %+v", staleChalResp)
		}

		setNow(time.Unix(1700000100, 0))
		expiredReq, _, _ := client.buildSignedRequest("u1", readerwire.ActionSearch, q0, client.seq+1, client.nextChal, getNow().Add(-60*time.Second), getNow().Add(-1*time.Second))
		rawExp := client.send(g1, expiredReq)
		var expResp encryptedResponse
		_ = json.Unmarshal(rawExp, &expResp)
		if expResp.OK || expResp.Code != readerwire.CodeGrantExpired {
			t.Fatalf("expected grant_expired, got %+v", expResp)
		}

		overTTLReq, _, _ := client.buildSignedRequest("u1", readerwire.ActionSearch, q0, client.seq+1, client.nextChal, getNow(), getNow().Add(readerwire.MaxGrantTTL+time.Second))
		rawOverTTL := client.send(g1, overTTLReq)
		var overTTLResp encryptedResponse
		_ = json.Unmarshal(rawOverTTL, &overTTLResp)
		if overTTLResp.OK || overTTLResp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("expected unauthorized for over-TTL grant, got %+v", overTTLResp)
		}

		client.ctrlSeq++
		var clientNonce [16]byte
		_, _ = rand.Read(clientNonce[:])
		nonceReqPlain, _ := json.Marshal(nonceReqPlaintext{ClientNonce: base64.StdEncoding.EncodeToString(clientNonce[:])})
		var aeadN [12]byte
		_, _ = rand.Read(aeadN[:])
		sealedNonceReq, _ := readerwire.SealAESGCM(client.keys.C2GKey, aeadN, nonceReqPlain, readerwire.NonceReqAAD(client.binding, client.ctrlSeq))
		nReq := nonceRequest{
			Version:    readerwire.ProtocolVersion,
			Op:         readerwire.OpNonce,
			Lease:      client.binding.Lease,
			SessionID:  client.binding.SessionID,
			CtrlSeq:    client.ctrlSeq,
			Nonce:      base64.StdEncoding.EncodeToString(aeadN[:]),
			Ciphertext: base64.StdEncoding.EncodeToString(sealedNonceReq),
		}
		rawNResp := client.send(g1, nReq)
		var nResp nonceResponse
		_ = json.Unmarshal(rawNResp, &nResp)
		if !nResp.OK {
			t.Fatalf("nonce refresh failed: %+v", nResp)
		}
		nRespNonceSlice, _ := readerwire.DecodeBase64Exact(nResp.Nonce, 12)
		var nRespNonce [12]byte
		copy(nRespNonce[:], nRespNonceSlice)
		nRespCT, _ := readerwire.DecodeBase64Strict(nResp.Ciphertext, 4096)
		nRespPlain, err := readerwire.OpenAESGCM(client.keys.G2CKey, nRespNonce, nRespCT, readerwire.NonceRespAAD(client.binding, client.ctrlSeq, clientNonce))
		if err != nil {
			t.Fatalf("decrypt nonce resp: %v", err)
		}
		var nInner nonceRespPlaintext
		_ = json.Unmarshal(nRespPlain, &nInner)
		freshChal, _ := readerwire.DecodeBase64Exact(nInner.NextChallenge, 32)
		copy(client.nextChal[:], freshChal)

		rawNReplay := client.send(g1, nReq)
		var nReplayResp nonceResponse
		_ = json.Unmarshal(rawNReplay, &nReplayResp)
		if nReplayResp.OK || nReplayResp.Code != readerwire.CodeReplay {
			t.Fatalf("expected nonce ctrl_seq replay rejection, got %+v", nReplayResp)
		}

		_, okAfterRefresh := client.doRequest(g1, "u1", readerwire.ActionSearch, q0)
		if !okAfterRefresh.OK || len(okAfterRefresh.IDs) != 1 {
			t.Fatalf("request after nonce refresh failed: %+v", okAfterRefresh)
		}

		rec2 := newFakeRecipient(t)
		g2, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec2, TmpDir: tmp, VerifyScratch: allowScratch, Now: getNow})
		defer func() { _ = g2.Close() }()
		client2 := newTestClient(t, priv, rec2, "alpha", "r1", "run-1", 2, getNow)
		_ = client2.attest(g2)
		_ = client2.challenge(g2)
		if resp := client2.open(g2, keyA1, ctA1, readerwire.DefaultChunkBytes); !resp.OK {
			t.Fatalf("open guest 2 failed: %+v", resp)
		}
		_, staleRead := client2.doRequest(g2, "u1", readerwire.ActionRead, handleFromGuest1)
		if staleRead.OK || staleRead.Code != readerwire.CodeStaleHandle {
			t.Fatalf("expected stale_handle on guest 2, got %+v", staleRead)
		}
		_, freshSearch := client2.doRequest(g2, "u1", readerwire.ActionSearch, q0)
		if !freshSearch.OK || len(freshSearch.IDs) != 1 || freshSearch.IDs[0] == handleFromGuest1 {
			t.Fatalf("expected new opaque handle on guest 2, got %+v", freshSearch)
		}
	})
}

func TestGuestConcurrentOpensSerializeCleanly(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 4)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rec := newFakeRecipient(t)
	g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: tmp, VerifyScratch: allowScratch})
	defer func() { _ = g.Close() }()

	client := newTestClient(t, priv, rec, "alpha", "r1", "run-1", 1, time.Now)
	_ = client.attest(g)
	_ = client.challenge(g)

	vaultEnv := rec.wrap(t, [32]byte(keyA1))
	ctHash := sha256.Sum256(ctA1)
	transcript := readerwire.OpenTranscript(readerwire.OpenParams{
		SessionBinding:        client.binding,
		RecipientKeyHash:      client.pubHash,
		ChallengeEnvelopeHash: client.chalEnvHash,
		VaultKeyEnvelopeHash:  sha256.Sum256(vaultEnv),
		CiphertextHash:        ctHash,
		CiphertextLen:         uint64(len(ctA1)),
		GuestChallenge:        client.nextChal,
	})
	openLine, _ := json.Marshal(openRequest{
		Version:          readerwire.ProtocolVersion,
		Op:               readerwire.OpOpen,
		Lease:            client.binding.Lease,
		SessionID:        client.binding.SessionID,
		Envelope:         base64.StdEncoding.EncodeToString(vaultEnv),
		CiphertextLen:    uint64(len(ctA1)),
		CiphertextSHA256: hex.EncodeToString(ctHash[:]),
		Chunk:            base64.StdEncoding.EncodeToString(ctA1),
		Signature:        base64.StdEncoding.EncodeToString(ed25519.Sign(priv, transcript)),
	})

	const workers = 6
	var wg sync.WaitGroup
	var succeeded atomic.Int32
	var invalidState atomic.Int32
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			raw, err := g.HandleLine(context.Background(), openLine)
			if err != nil {
				t.Errorf("unexpected HandleLine err: %v", err)
				return
			}
			var resp openResponse
			_ = json.Unmarshal(raw, &resp)
			if resp.OK && resp.Done {
				succeeded.Add(1)
			} else if resp.Code == readerwire.CodeInvalidState {
				invalidState.Add(1)
			} else {
				t.Errorf("unexpected concurrent open response: %+v", resp)
			}
		}()
	}
	close(start)
	wg.Wait()

	if succeeded.Load() != 1 || invalidState.Load() != workers-1 {
		t.Fatalf("expected 1 success and %d invalid_state, got %d and %d", workers-1, succeeded.Load(), invalidState.Load())
	}
}

func TestScratchParsers(t *testing.T) {
	hasSwap, err := parseProcSwapsHasActive("Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n")
	if err != nil || hasSwap {
		t.Fatalf("expected no active swap, got hasSwap=%v err=%v", hasSwap, err)
	}
	hasSwap, err = parseProcSwapsHasActive("Filename\tType\tSize\tUsed\tPriority\n/var/lib/swap file 1024 0 -1\n")
	if err != nil || !hasSwap {
		t.Fatalf("expected active swap, got hasSwap=%v err=%v", hasSwap, err)
	}
	if _, err := parseProcSwapsHasActive("garbage"); err == nil {
		t.Fatal("expected error for malformed /proc/swaps")
	}

	cgPath, err := parseProcSelfCgroupV2Path("0::/\n")
	if err != nil || cgPath != "/" {
		t.Fatalf("expected /, got %q (%v)", cgPath, err)
	}
	cgPath, err = parseProcSelfCgroupV2Path("0::/docker/abc123\n")
	if err != nil || cgPath != "/docker/abc123" {
		t.Fatalf("expected /docker/abc123, got %q (%v)", cgPath, err)
	}
	if _, err := parseProcSelfCgroupV2Path("1:memory:/legacy\n"); err == nil {
		t.Fatal("expected error without cgroup v2 entry")
	}

	if !isZeroSwapLimit("0\n", "0\n") {
		t.Fatal("expected 0/0 to pass")
	}
	if isZeroSwapLimit("max\n", "0\n") || isZeroSwapLimit("0\n", "4096\n") {
		t.Fatal("expected non-zero swap limit/current to fail")
	}
}

func TestServeStdioRejectsMalformedAndOversizedFrames(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"empty line", "\n"},
		{"invalid json", "{bad\n"},
		{"null json", "null\n"},
		{"unterminated line", `{"v":1,"op":"attest"}`},
		{"trailing token", `{"v":1,"op":"attest"} {}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := newFakeRecipient(t)
			g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: t.TempDir(), VerifyScratch: allowScratch})
			var out bytes.Buffer
			err := g.ServeStdio(context.Background(), strings.NewReader(tc.input), &out)
			if err == nil {
				t.Fatalf("expected error for %s, stdout=%q", tc.name, out.String())
			}
			if out.Len() != 0 {
				t.Fatalf("expected empty stdout on framing error, got %q", out.String())
			}
		})
	}

	rec := newFakeRecipient(t)
	g, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec, TmpDir: t.TempDir(), VerifyScratch: allowScratch})
	var out bytes.Buffer
	if err := g.ServeStdio(context.Background(), strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected nil on clean EOF, got %v", err)
	}

	oversized := io.LimitReader(strings.NewReader(strings.Repeat("a", readerwire.MaxLineBytes+10)), int64(readerwire.MaxLineBytes+10))
	rec2 := newFakeRecipient(t)
	g2, _ := NewGuest(GuestConfig{Vault: "alpha", Issuer: pub, Recipient: rec2, TmpDir: t.TempDir(), VerifyScratch: allowScratch})
	if err := g2.ServeStdio(context.Background(), oversized, &out); !errors.Is(err, readerwire.ErrMessageTooLong) {
		t.Fatalf("expected ErrMessageTooLong, got %v", err)
	}
}
