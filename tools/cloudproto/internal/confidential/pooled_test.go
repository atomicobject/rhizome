package confidential

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type fakePooledRecipient struct {
	mu           sync.Mutex
	key          *rsa.PrivateKey
	pubDER       []byte
	swapAttestPK bool
	prepared     bool
	bound        bool
	boundRun     string
	boundVault   string
	pcr16        [48]byte
	prepareHits  atomic.Int32
	bindHits     atomic.Int32
	attestHits   atomic.Int32
	unwrapHits   atomic.Int32
	closed       atomic.Bool
}

func newFakePooledRecipient(t *testing.T) *fakePooledRecipient {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal spki: %v", err)
	}
	return &fakePooledRecipient{key: key, pubDER: pubDER}
}

func (f *fakePooledRecipient) Prepare(_ context.Context) ([]byte, error) {
	f.prepareHits.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.prepared || f.bound {
		return nil, ErrRecipientProtocol
	}
	f.prepared = true
	return bytes.Clone(f.pubDER), nil
}

func (f *fakePooledRecipient) Bind(_ context.Context, run, vault string) error {
	f.bindHits.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.prepared || f.bound {
		return ErrRecipientProtocol
	}
	h := sha512.New384()
	_, _ = h.Write(f.pcr16[:])
	var data []byte
	for _, value := range []string{"rhizome-cloudproto-pcr16-vault-binding-v2", run, vault} {
		data = binary.BigEndian.AppendUint32(data, uint32(len(value)))
		data = append(data, value...)
	}
	_, _ = h.Write(data)
	h.Sum(f.pcr16[:0])
	f.bound = true
	f.boundRun = run
	f.boundVault = vault
	return nil
}

func (f *fakePooledRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	f.attestHits.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.bound {
		return nil, nil, ErrRecipientProtocol
	}
	pubDER := f.pubDER
	if f.swapAttestPK {
		other, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, nil, err
		}
		pubDER, err = x509.MarshalPKIXPublicKey(&other.PublicKey)
		if err != nil {
			return nil, nil, err
		}
	}
	doc, _ := json.Marshal(map[string]any{
		"test_only":    true,
		"pooled":       true,
		"nonce":        base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key":   base64.StdEncoding.EncodeToString(pubDER),
		"run":          f.boundRun,
		"vault":        f.boundVault,
		"pcr16":        hex.EncodeToString(f.pcr16[:]),
		"pcr16_locked": true,
	})
	return doc, bytes.Clone(pubDER), nil
}

func (f *fakePooledRecipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	f.unwrapHits.Add(1)
	var out [32]byte
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, f.key, envelope, []byte(testEnvelopeLabel))
	if err != nil || len(plain) != 32 {
		return out, ErrRecipientProtocol
	}
	copy(out[:], plain)
	return out, nil
}

func (f *fakePooledRecipient) Close() error {
	f.closed.Store(true)
	return nil
}

func (f *fakePooledRecipient) wrap(t *testing.T, secret [32]byte) []byte {
	t.Helper()
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &f.key.PublicKey, secret[:], []byte(testEnvelopeLabel))
	if err != nil {
		t.Fatalf("encrypt oaep: %v", err)
	}
	return ct
}

type pooledTestHarness struct {
	t               *testing.T
	priv            ed25519.PrivateKey
	rec             *fakePooledRecipient
	inW             *io.PipeWriter
	outR            *io.PipeReader
	doneCh          chan struct{}
	exitErr         error
	writeMu         sync.Mutex
	capturedMu      sync.Mutex
	capturedFrames  [][]byte
	fingerprintHex  string
	fingerprint     [32]byte
	assignChalHex   string
	assignChallenge [32]byte
	attestNonce     [32]byte
	binding         readerwire.SessionBinding
	chalEnvHash     [32]byte
	keys            readerwire.PooledSessionKeys
	handshakeNonce  [32]byte
	sessionNonce    [32]byte
	nowFn           func() time.Time
}

func startPooledHarness(
	t *testing.T,
	pub ed25519.PublicKey,
	priv ed25519.PrivateKey,
	rec *fakePooledRecipient,
	cfg PooledGuestConfig,
) *pooledTestHarness {
	t.Helper()
	if cfg.Issuer == nil {
		cfg.Issuer = pub
	}
	if cfg.Recipient == nil {
		cfg.Recipient = rec
	}
	if cfg.VerifyScratch == nil {
		cfg.VerifyScratch = allowScratch
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	g, err := NewPooledGuest(cfg)
	if err != nil {
		t.Fatalf("NewPooledGuest: %v", err)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	doneCh := make(chan struct{})
	h := &pooledTestHarness{
		t:      t,
		priv:   priv,
		rec:    rec,
		inW:    inW,
		outR:   outR,
		doneCh: doneCh,
		nowFn:  cfg.Now,
	}
	go func() {
		h.exitErr = g.ServeStdio(context.Background(), inR, outW)
		_ = outW.Close()
		_ = inR.Close()
		close(doneCh)
	}()

	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			t.Errorf("pooled guest did not exit during cleanup")
		}
	})

	helloRaw := h.readFrame()
	var hello pooledHelloMessage
	if err := json.Unmarshal(helloRaw, &hello); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	if hello.Version != readerwire.PooledProtocolVersion || hello.Op != readerwire.OpHello || !hello.OK {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	fp, err := readerwire.DecodeHex32(hello.Fingerprint)
	if err != nil {
		t.Fatalf("bad hello fingerprint: %v", err)
	}
	ch, err := readerwire.DecodeHex32(hello.Challenge)
	if err != nil {
		t.Fatalf("bad hello challenge: %v", err)
	}
	h.fingerprintHex = hello.Fingerprint
	h.fingerprint = fp
	h.assignChalHex = hello.Challenge
	h.assignChallenge = ch
	return h
}

func (h *pooledTestHarness) waitExit() error {
	h.t.Helper()
	select {
	case <-h.doneCh:
		return h.exitErr
	case <-time.After(5 * time.Second):
		h.t.Fatal("pooled guest did not exit")
		return nil
	}
}

func (h *pooledTestHarness) writeJSON(msg any) {
	h.t.Helper()
	raw, err := json.Marshal(msg)
	if err != nil {
		h.t.Fatalf("marshal msg: %v", err)
	}
	h.writeRawFrame(raw)
}

func (h *pooledTestHarness) writeRawFrame(payload []byte) {
	h.t.Helper()
	h.capturedMu.Lock()
	h.capturedFrames = append(h.capturedFrames, bytes.Clone(payload))
	h.capturedMu.Unlock()

	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if err := writeFramed(h.inW, payload); err != nil {
		h.t.Fatalf("writeFramed: %v", err)
	}
}

func (h *pooledTestHarness) readFrame() []byte {
	h.t.Helper()
	raw, eof, err := readBoundedFrame(h.outR, readerwire.MaxV2ReplyFrameBytes)
	if err != nil || eof {
		h.t.Fatalf("readBoundedFrame: eof=%v err=%v", eof, err)
	}
	h.capturedMu.Lock()
	h.capturedFrames = append(h.capturedFrames, bytes.Clone(raw))
	h.capturedMu.Unlock()
	return raw
}

func (h *pooledTestHarness) readAttestationNonce(transcript []byte) [32]byte {
	h.t.Helper()
	var assignResp pooledAssignResponse
	if err := json.Unmarshal(h.readFrame(), &assignResp); err != nil || !assignResp.OK {
		h.t.Fatalf("assign failed: resp=%+v err=%v", assignResp, err)
	}
	key, err := readerwire.DecodeBase64Exact(assignResp.ModelPublicKey, ed25519.PublicKeySize)
	if err != nil {
		h.t.Fatal(err)
	}
	return readerwire.ModelAttestNonceV2(transcript, key)
}

func (h *pooledTestHarness) handshake(run, vault, rev string, gen uint64, vaultKey snapshot.Key, ciphertext []byte) {
	h.t.Helper()
	var leaseRaw [16]byte
	var sessRaw [32]byte
	_, _ = rand.Read(leaseRaw[:])
	_, _ = rand.Read(sessRaw[:])
	_, _ = rand.Read(h.attestNonce[:])
	h.binding = readerwire.SessionBinding{
		Run:        run,
		Vault:      vault,
		Revision:   rev,
		Lease:      hex.EncodeToString(leaseRaw[:]),
		Generation: gen,
		SessionID:  hex.EncodeToString(sessRaw[:]),
	}

	assignTranscript := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
		SessionBinding:      h.binding,
		RecipientKeyHash:    h.fingerprint,
		AssignmentChallenge: h.assignChallenge,
		AttestNonce:         h.attestNonce,
	})
	h.writeJSON(pooledAssignRequest{
		Version:     readerwire.PooledProtocolVersion,
		Op:          readerwire.OpAssign,
		Run:         h.binding.Run,
		Vault:       h.binding.Vault,
		Revision:    h.binding.Revision,
		Lease:       h.binding.Lease,
		Generation:  h.binding.Generation,
		SessionID:   h.binding.SessionID,
		Fingerprint: h.fingerprintHex,
		Challenge:   h.assignChalHex,
		AttestNonce: base64.StdEncoding.EncodeToString(h.attestNonce[:]),
		Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(h.priv, assignTranscript)),
	})
	h.attestNonce = h.readAttestationNonce(assignTranscript)

	var secret [32]byte
	_, _ = rand.Read(secret[:])
	chalEnv := h.rec.wrap(h.t, secret)
	h.chalEnvHash = sha256.Sum256(chalEnv)
	chalTranscript := readerwire.ChallengeTranscriptV2(readerwire.ChallengeParamsV2{
		SessionBinding:        h.binding,
		RecipientKeyHash:      h.fingerprint,
		AssignmentChallenge:   h.assignChallenge,
		AttestNonce:           h.attestNonce,
		ChallengeEnvelopeHash: h.chalEnvHash,
	})
	chalTransHash := sha256.Sum256(chalTranscript)
	keys, err := readerwire.DerivePooledSessionKeys(secret, chalTransHash)
	if err != nil {
		h.t.Fatalf("derive keys: %v", err)
	}
	h.keys = keys

	h.writeJSON(pooledChallengeRequest{
		Version:   readerwire.PooledProtocolVersion,
		Op:        readerwire.OpChallenge,
		Lease:     h.binding.Lease,
		SessionID: h.binding.SessionID,
		Envelope:  base64.StdEncoding.EncodeToString(chalEnv),
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(h.priv, chalTranscript)),
	})
	var chalResp pooledChallengeResponse
	if err := json.Unmarshal(h.readFrame(), &chalResp); err != nil || !chalResp.OK {
		h.t.Fatalf("challenge failed: resp=%+v err=%v", chalResp, err)
	}
	hsSlice, _ := base64.StdEncoding.DecodeString(chalResp.GuestChallenge)
	copy(h.handshakeNonce[:], hsSlice)
	gotProof, _ := base64.StdEncoding.DecodeString(chalResp.Proof)
	wantProof := readerwire.ComputeProofV2(keys.ProofKey, chalTransHash, h.handshakeNonce)
	if !hmac.Equal(gotProof, wantProof[:]) {
		h.t.Fatal("proof mismatch")
	}

	vaultEnv := h.rec.wrap(h.t, [32]byte(vaultKey))
	ctHash := sha256.Sum256(ciphertext)
	openTranscript := readerwire.OpenTranscriptV2(readerwire.OpenParamsV2{
		SessionBinding:        h.binding,
		RecipientKeyHash:      h.fingerprint,
		AssignmentChallenge:   h.assignChallenge,
		ChallengeEnvelopeHash: h.chalEnvHash,
		VaultKeyEnvelopeHash:  sha256.Sum256(vaultEnv),
		CiphertextHash:        ctHash,
		CiphertextLen:         uint64(len(ciphertext)),
		HandshakeNonce:        h.handshakeNonce,
	})

	openReq := pooledOpenRequest{
		Version:          readerwire.PooledProtocolVersion,
		Op:               readerwire.OpOpen,
		Lease:            h.binding.Lease,
		SessionID:        h.binding.SessionID,
		Envelope:         base64.StdEncoding.EncodeToString(vaultEnv),
		CiphertextLen:    uint64(len(ciphertext)),
		CiphertextSHA256: hex.EncodeToString(ctHash[:]),
		Signature:        base64.StdEncoding.EncodeToString(ed25519.Sign(h.priv, openTranscript)),
	}
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		h.writeJSON(openReq)
		h.writeRawFrame(ciphertext)
	}()

	var openResp pooledOpenResponse
	if err := json.Unmarshal(h.readFrame(), &openResp); err != nil || !openResp.OK || !openResp.Done {
		h.t.Fatalf("open failed: resp=%+v err=%v", openResp, err)
	}
	<-writeDone

	ackCT, _ := base64.StdEncoding.DecodeString(openResp.Ciphertext)
	ackPlain, err := readerwire.OpenAESGCM(
		h.keys.G2CKey,
		readerwire.DeriveDirectionalNonceV2(h.keys.G2CIV, dirG2CReply, 0),
		ackCT,
		readerwire.OpenAckAADV2(h.binding, ctHash, h.handshakeNonce),
	)
	if err != nil {
		h.t.Fatalf("open ack decrypt: %v", err)
	}
	var ack pooledOpenAckPlaintext
	if err := json.Unmarshal(ackPlain, &ack); err != nil {
		h.t.Fatalf("unmarshal open ack: %v", err)
	}
	sn, err := readerwire.DecodeBase64Exact(ack.SessionNonce, 32)
	if err != nil {
		h.t.Fatalf("bad session_nonce: %v", err)
	}
	copy(h.sessionNonce[:], sn)
}

func (h *pooledTestHarness) makeRequest(subject, op, value string, seq uint64, issuedAt, expiresAt time.Time) (pooledEncryptedRequest, [32]byte, [16]byte) {
	h.t.Helper()
	var reqNonce [16]byte
	_, _ = rand.Read(reqNonce[:])
	digest := readerwire.RequestDigestV2(op, value)
	gt := readerwire.GrantTranscriptV2(readerwire.GrantParamsV2{
		SessionBinding:   h.binding,
		RecipientKeyHash: h.fingerprint,
		Subject:          subject,
		Operation:        op,
		Seq:              seq,
		RequestDigest:    digest,
		SessionNonce:     h.sessionNonce,
		RequestNonce:     reqNonce,
		IssuedAtMS:       issuedAt.UnixMilli(),
		ExpiresAtMS:      expiresAt.UnixMilli(),
	})
	innerBytes, _ := json.Marshal(pooledInnerRequestPlaintext{
		Grant: pooledWireGrant{
			Run:              h.binding.Run,
			Vault:            h.binding.Vault,
			Revision:         h.binding.Revision,
			Lease:            h.binding.Lease,
			Generation:       h.binding.Generation,
			SessionID:        h.binding.SessionID,
			RecipientKeyHash: h.fingerprintHex,
			Subject:          subject,
			Operation:        op,
			Seq:              seq,
			RequestDigest:    hex.EncodeToString(digest[:]),
			SessionNonce:     base64.StdEncoding.EncodeToString(h.sessionNonce[:]),
			RequestNonce:     base64.StdEncoding.EncodeToString(reqNonce[:]),
			IssuedAtMS:       issuedAt.UnixMilli(),
			ExpiresAtMS:      expiresAt.UnixMilli(),
			Signature:        base64.StdEncoding.EncodeToString(ed25519.Sign(h.priv, gt)),
		},
		Value: value,
	})
	sealed, err := readerwire.SealAESGCM(
		h.keys.C2GKey,
		readerwire.DeriveDirectionalNonceV2(h.keys.C2GIV, dirC2GReq, seq),
		innerBytes,
		readerwire.RequestAADV2(h.binding, seq),
	)
	if err != nil {
		h.t.Fatalf("seal req: %v", err)
	}
	return pooledEncryptedRequest{
		Version:    readerwire.PooledProtocolVersion,
		Op:         readerwire.OpRequest,
		Lease:      h.binding.Lease,
		SessionID:  h.binding.SessionID,
		Seq:        seq,
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	}, digest, reqNonce
}

func (h *pooledTestHarness) decryptReply(raw []byte, digestBySeq map[uint64][32]byte, nonceBySeq map[uint64][16]byte) (pooledEncryptedResponse, map[string]any) {
	h.t.Helper()
	var resp pooledEncryptedResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		h.t.Fatalf("unmarshal reply: %v", err)
	}
	if !resp.OK {
		return resp, nil
	}
	ct, err := readerwire.DecodeBase64Strict(resp.Ciphertext, readerwire.MaxV2ReplyFrameBytes)
	if err != nil {
		h.t.Fatalf("decode reply ct: %v", err)
	}
	plain, err := readerwire.OpenAESGCM(
		h.keys.G2CKey,
		readerwire.DeriveDirectionalNonceV2(h.keys.G2CIV, dirG2CReply, resp.Seq),
		ct,
		readerwire.ResponseAADV2(h.binding, resp.Seq, digestBySeq[resp.Seq], nonceBySeq[resp.Seq]),
	)
	if err != nil {
		h.t.Fatalf("decrypt reply seq=%d: %v", resp.Seq, err)
	}
	var inner map[string]any
	if err := json.Unmarshal(plain, &inner); err != nil {
		h.t.Fatalf("unmarshal inner reply: %v", err)
	}
	return resp, inner
}

func TestReplayWindowOutOfOrderAndBounds(t *testing.T) {
	var w replayWindow
	if w.mark(0) {
		t.Fatal("seq 0 must be rejected")
	}
	if w.mark(maxValidSeq + 1) {
		t.Fatal("seq above maxValidSeq must be rejected")
	}
	if !w.mark(5) || !w.mark(3) || !w.mark(1) || !w.mark(4) || !w.mark(2) {
		t.Fatal("out-of-order sequences within window should be accepted")
	}
	for _, dup := range []uint64{1, 2, 3, 4, 5} {
		if w.mark(dup) {
			t.Fatalf("duplicate seq %d accepted", dup)
		}
	}
	if !w.mark(65) {
		t.Fatal("seq 65 should advance window")
	}
	if w.mark(1) {
		t.Fatal("seq 1 fell below 64-slot window and must be rejected")
	}
	if !w.mark(6) {
		t.Fatal("seq 6 still inside 64-slot window and unseen should be accepted")
	}
	if w.mark(6) {
		t.Fatal("duplicate seq 6 must be rejected")
	}
	if !w.mark(200) {
		t.Fatal("large jump seq 200 should succeed")
	}
	if w.mark(136) {
		t.Fatal("seq 136 is 64 behind 200 and must be rejected")
	}
	if !w.mark(137) {
		t.Fatal("seq 137 is 63 behind 200 and must be accepted")
	}
}

func TestPooledGuestConcurrentOutOfOrderCancelAndIsolation(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 16)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Unix(1700000000, 0)

	seq1Started := make(chan struct{})
	releaseSeq1 := make(chan struct{})
	seq3Started := make(chan struct{})
	blockAll := make(chan struct{})
	var blockedCount atomic.Int32
	eightBlocked := make(chan struct{})

	rec := newFakePooledRecipient(t)
	h := startPooledHarness(t, pub, priv, rec, PooledGuestConfig{
		TmpDir: tmp,
		Now:    func() time.Time { return now },
		OnBeforeExec: func(ctx context.Context, seq uint64, op, value string) {
			switch {
			case seq == 1:
				close(seq1Started)
				select {
				case <-releaseSeq1:
				case <-ctx.Done():
				}
			case seq == 3:
				close(seq3Started)
				<-ctx.Done()
			case seq >= 10 && seq <= 17:
				if blockedCount.Add(1) == 8 {
					close(eightBlocked)
				}
				select {
				case <-blockAll:
				case <-ctx.Done():
				}
			}
		},
	})
	h.handshake("run-1", "alpha", "r1", 1, keyA1, ctA1)
	if !rec.closed.Load() {
		t.Fatal("expected recipient helper closed immediately after open")
	}

	q0, wantBody0 := snapshot.Fixture("alpha", "r1", 0)
	q1, _ := snapshot.Fixture("alpha", "r1", 1)

	digests := make(map[uint64][32]byte)
	nonces := make(map[uint64][16]byte)

	// Send seq 1 (blocked in hook) and seq 2 (immediate) -> seq 2 must complete BEFORE seq 1!
	req1, d1, n1 := h.makeRequest("u1", readerwire.ActionSearch, q0, 1, now, now.Add(readerwire.DefaultGrantTTL))
	req2, d2, n2 := h.makeRequest("u2", readerwire.ActionSearch, q1, 2, now, now.Add(readerwire.DefaultGrantTTL))
	digests[1], nonces[1] = d1, n1
	digests[2], nonces[2] = d2, n2

	h.writeJSON(req1)
	<-seq1Started
	h.writeJSON(req2)

	rFirst, innerFirst := h.decryptReply(h.readFrame(), digests, nonces)
	if !rFirst.OK || rFirst.Seq != 2 || innerFirst["ok"] != true {
		t.Fatalf("expected seq 2 out-of-order first, got seq=%d inner=%+v", rFirst.Seq, innerFirst)
	}
	close(releaseSeq1)
	rSecond, innerSecond := h.decryptReply(h.readFrame(), digests, nonces)
	if !rSecond.OK || rSecond.Seq != 1 || innerSecond["ok"] != true {
		t.Fatalf("expected seq 1 second, got seq=%d inner=%+v", rSecond.Seq, innerSecond)
	}

	// Verify read body matches exact bytes.
	ids0 := innerSecond["ids"].([]any)
	reqRead, dr, nr := h.makeRequest("u1", readerwire.ActionRead, ids0[0].(string), 4, now, now.Add(readerwire.DefaultGrantTTL))
	digests[4], nonces[4] = dr, nr
	h.writeJSON(reqRead)
	_, innerRead := h.decryptReply(h.readFrame(), digests, nonces)
	gotBody, _ := base64.StdEncoding.DecodeString(innerRead["body"].(string))
	if !bytes.Equal(gotBody, wantBody0) {
		t.Fatal("exact note body mismatch")
	}

	// Explicit cancellation of in-flight seq 3 while seq 5 executes cleanly.
	req3, d3, n3 := h.makeRequest("u1", readerwire.ActionSearch, q0, 3, now, now.Add(readerwire.DefaultGrantTTL))
	digests[3], nonces[3] = d3, n3
	h.writeJSON(req3)
	<-seq3Started

	cancelPlain, _ := json.Marshal(pooledCancelPlaintext{TargetSeq: 3})
	cancelCT, err := readerwire.SealAESGCM(
		h.keys.C2GKey,
		readerwire.DeriveDirectionalNonceV2(h.keys.C2GIV, dirC2GCancel, 1),
		cancelPlain,
		readerwire.CancelAADV2(h.binding, 1),
	)
	if err != nil {
		t.Fatalf("seal cancel: %v", err)
	}
	h.writeJSON(pooledCancelRequest{
		Version:    readerwire.PooledProtocolVersion,
		Op:         readerwire.OpCancel,
		Lease:      h.binding.Lease,
		SessionID:  h.binding.SessionID,
		CancelSeq:  1,
		Ciphertext: base64.StdEncoding.EncodeToString(cancelCT),
	})
	rCancel, innerCancel := h.decryptReply(h.readFrame(), digests, nonces)
	if !rCancel.OK || rCancel.Seq != 3 || innerCancel["ok"] != false || innerCancel["code"] != readerwire.CodeCancelled {
		t.Fatalf("expected isolated cancelled reply for seq 3, got resp=%+v inner=%+v", rCancel, innerCancel)
	}

	// Isolated errors: stale_handle, expired grant — session remains healthy!
	reqStale, ds, ns := h.makeRequest("u1", readerwire.ActionRead, "n_stale_handle", 5, now, now.Add(readerwire.DefaultGrantTTL))
	digests[5], nonces[5] = ds, ns
	h.writeJSON(reqStale)
	_, innerStale := h.decryptReply(h.readFrame(), digests, nonces)
	if innerStale["ok"] != false || innerStale["code"] != readerwire.CodeStaleHandle {
		t.Fatalf("expected stale_handle, got %+v", innerStale)
	}

	reqExp, de, ne := h.makeRequest("u1", readerwire.ActionSearch, q0, 6, now.Add(-60*time.Second), now.Add(-10*time.Second))
	digests[6], nonces[6] = de, ne
	h.writeJSON(reqExp)
	_, innerExp := h.decryptReply(h.readFrame(), digests, nonces)
	if innerExp["ok"] != false || innerExp["code"] != readerwire.CodeGrantExpired {
		t.Fatalf("expected isolated grant_expired, got %+v", innerExp)
	}

	// Fill all 8 concurrency slots (seq 10..17), verify seq 18 gets isolated busy!
	for seq := uint64(10); seq <= 17; seq++ {
		rq, d, n := h.makeRequest("u1", readerwire.ActionSearch, q0, seq, now, now.Add(readerwire.DefaultGrantTTL))
		digests[seq], nonces[seq] = d, n
		h.writeJSON(rq)
	}
	<-eightBlocked
	req18, d18, n18 := h.makeRequest("u1", readerwire.ActionSearch, q0, 18, now, now.Add(readerwire.DefaultGrantTTL))
	digests[18], nonces[18] = d18, n18
	h.writeJSON(req18)
	r18, inner18 := h.decryptReply(h.readFrame(), digests, nonces)
	if !r18.OK || r18.Seq != 18 || inner18["ok"] != false || inner18["code"] != readerwire.CodeBusy {
		t.Fatalf("expected isolated busy for 9th concurrent op, got resp=%+v inner=%+v", r18, inner18)
	}
	close(blockAll)
	seen := make(map[uint64]bool)
	for i := 0; i < 8; i++ {
		r, inner := h.decryptReply(h.readFrame(), digests, nonces)
		if !r.OK || inner["ok"] != true {
			t.Fatalf("unexpected reply in 8-way batch: resp=%+v inner=%+v", r, inner)
		}
		seen[r.Seq] = true
	}
	if len(seen) != 8 {
		t.Fatalf("expected 8 distinct replies, got %d", len(seen))
	}

	// Canary scan: no query, body, handle, or subject appears on the wire.
	h.capturedMu.Lock()
	defer h.capturedMu.Unlock()
	for i, frame := range h.capturedFrames {
		for _, canary := range []string{q0, q1, "Synthetic Note 00000", ids0[0].(string), `"u1"`, `"u2"`} {
			if bytes.Contains(frame, []byte(canary)) {
				t.Fatalf("frame %d leaked canary %q", i, canary)
			}
		}
	}
}

func TestPooledGuestSecurityRejectionsFailClosed(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 8)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, wrongPriv, _ := ed25519.GenerateKey(rand.Reader)

	t.Run("bad assign signature fails closed before bind", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		h := startPooledHarness(t, pub, wrongPriv, rec, PooledGuestConfig{TmpDir: tmp})
		var an [32]byte
		_, _ = rand.Read(an[:])
		b := readerwire.SessionBinding{Run: "run-1", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1, SessionID: "sess-1"}
		tr := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
			SessionBinding: b, RecipientKeyHash: h.fingerprint, AssignmentChallenge: h.assignChallenge, AttestNonce: an,
		})
		h.writeJSON(pooledAssignRequest{
			Version: readerwire.PooledProtocolVersion, Op: readerwire.OpAssign,
			Run: b.Run, Vault: b.Vault, Revision: b.Revision, Lease: b.Lease, Generation: b.Generation, SessionID: b.SessionID,
			Fingerprint: h.fingerprintHex, Challenge: h.assignChalHex,
			AttestNonce: base64.StdEncoding.EncodeToString(an[:]),
			Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(wrongPriv, tr)),
		})
		var resp pooledErrorResponse
		_ = json.Unmarshal(h.readFrame(), &resp)
		if resp.OK || resp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("expected unauthorized, got %+v", resp)
		}
		if rec.bindHits.Load() != 0 || rec.attestHits.Load() != 0 {
			t.Fatalf("recipient Bind/Attest called before signature verification")
		}
		if err := h.waitExit(); err == nil {
			t.Fatal("expected guest to fail closed on bad assign signature")
		}
	})

	t.Run("swapped public key in attest fails closed", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		rec.swapAttestPK = true
		h := startPooledHarness(t, pub, priv, rec, PooledGuestConfig{TmpDir: tmp})
		var an [32]byte
		_, _ = rand.Read(an[:])
		b := readerwire.SessionBinding{Run: "run-1", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1, SessionID: "sess-1"}
		tr := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
			SessionBinding: b, RecipientKeyHash: h.fingerprint, AssignmentChallenge: h.assignChallenge, AttestNonce: an,
		})
		h.writeJSON(pooledAssignRequest{
			Version: readerwire.PooledProtocolVersion, Op: readerwire.OpAssign,
			Run: b.Run, Vault: b.Vault, Revision: b.Revision, Lease: b.Lease, Generation: b.Generation, SessionID: b.SessionID,
			Fingerprint: h.fingerprintHex, Challenge: h.assignChalHex,
			AttestNonce: base64.StdEncoding.EncodeToString(an[:]),
			Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(priv, tr)),
		})
		var resp pooledErrorResponse
		_ = json.Unmarshal(h.readFrame(), &resp)
		if resp.OK || resp.Code != readerwire.CodeRecipientError {
			t.Fatalf("expected recipient_error on swapped attest key, got %+v", resp)
		}
		if err := h.waitExit(); err == nil {
			t.Fatal("expected guest to exit on swapped attest key")
		}
	})

	t.Run("tampered raw ciphertext body fails closed before vault key unwrap", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		h := startPooledHarness(t, pub, priv, rec, PooledGuestConfig{TmpDir: tmp})
		var an [32]byte
		_, _ = rand.Read(an[:])
		h.binding = readerwire.SessionBinding{Run: "run-1", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1, SessionID: "sess-1"}
		tr := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
			SessionBinding: h.binding, RecipientKeyHash: h.fingerprint, AssignmentChallenge: h.assignChallenge, AttestNonce: an,
		})
		h.writeJSON(pooledAssignRequest{
			Version: readerwire.PooledProtocolVersion, Op: readerwire.OpAssign,
			Run: h.binding.Run, Vault: h.binding.Vault, Revision: h.binding.Revision, Lease: h.binding.Lease,
			Generation: h.binding.Generation, SessionID: h.binding.SessionID,
			Fingerprint: h.fingerprintHex, Challenge: h.assignChalHex,
			AttestNonce: base64.StdEncoding.EncodeToString(an[:]),
			Signature:   base64.StdEncoding.EncodeToString(ed25519.Sign(priv, tr)),
		})
		an = h.readAttestationNonce(tr)

		var secret [32]byte
		_, _ = rand.Read(secret[:])
		chalEnv := rec.wrap(t, secret)
		h.chalEnvHash = sha256.Sum256(chalEnv)
		ctr := readerwire.ChallengeTranscriptV2(readerwire.ChallengeParamsV2{
			SessionBinding: h.binding, RecipientKeyHash: h.fingerprint, AssignmentChallenge: h.assignChallenge,
			AttestNonce: an, ChallengeEnvelopeHash: h.chalEnvHash,
		})
		h.writeJSON(pooledChallengeRequest{
			Version: readerwire.PooledProtocolVersion, Op: readerwire.OpChallenge, Lease: h.binding.Lease, SessionID: h.binding.SessionID,
			Envelope: base64.StdEncoding.EncodeToString(chalEnv), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, ctr)),
		})
		var chalResp pooledChallengeResponse
		_ = json.Unmarshal(h.readFrame(), &chalResp)
		hs, _ := base64.StdEncoding.DecodeString(chalResp.GuestChallenge)
		copy(h.handshakeNonce[:], hs)
		unwrapsBeforeOpen := rec.unwrapHits.Load()

		vaultEnv := rec.wrap(t, [32]byte(keyA1))
		ctHash := sha256.Sum256(ctA1)
		openTr := readerwire.OpenTranscriptV2(readerwire.OpenParamsV2{
			SessionBinding: h.binding, RecipientKeyHash: h.fingerprint, AssignmentChallenge: h.assignChallenge,
			ChallengeEnvelopeHash: h.chalEnvHash, VaultKeyEnvelopeHash: sha256.Sum256(vaultEnv),
			CiphertextHash: ctHash, CiphertextLen: uint64(len(ctA1)), HandshakeNonce: h.handshakeNonce,
		})
		badCT := bytes.Clone(ctA1)
		badCT[len(badCT)/2] ^= 0xff

		go func() {
			h.writeJSON(pooledOpenRequest{
				Version: readerwire.PooledProtocolVersion, Op: readerwire.OpOpen, Lease: h.binding.Lease, SessionID: h.binding.SessionID,
				Envelope: base64.StdEncoding.EncodeToString(vaultEnv), CiphertextLen: uint64(len(ctA1)),
				CiphertextSHA256: hex.EncodeToString(ctHash[:]),
				Signature:        base64.StdEncoding.EncodeToString(ed25519.Sign(priv, openTr)),
			})
			h.writeRawFrame(badCT)
		}()

		var openErr pooledErrorResponse
		_ = json.Unmarshal(h.readFrame(), &openErr)
		if openErr.OK || openErr.Code != readerwire.CodeSnapshotError {
			t.Fatalf("expected snapshot_error on tampered raw body, got %+v", openErr)
		}
		if rec.unwrapHits.Load() != unwrapsBeforeOpen {
			t.Fatal("vault key unwrap called despite raw ciphertext digest mismatch")
		}
		if err := h.waitExit(); err == nil {
			t.Fatal("expected guest to fail closed")
		}
	})

	t.Run("replayed request fails closed even after clock rewind", func(t *testing.T) {
		var clockMu sync.Mutex
		now := time.Unix(1700000000, 0)
		getNow := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}

		rec := newFakePooledRecipient(t)
		h := startPooledHarness(t, pub, priv, rec, PooledGuestConfig{TmpDir: tmp, Now: getNow})
		h.handshake("run-1", "alpha", "r1", 1, keyA1, ctA1)

		q0, _ := snapshot.Fixture("alpha", "r1", 0)
		req1, d1, n1 := h.makeRequest("u1", readerwire.ActionSearch, q0, 1, getNow(), getNow().Add(readerwire.DefaultGrantTTL))
		h.writeJSON(req1)
		r1, inner1 := h.decryptReply(h.readFrame(), map[uint64][32]byte{1: d1}, map[uint64][16]byte{1: n1})
		if !r1.OK || inner1["ok"] != true {
			t.Fatalf("initial req failed: %+v", inner1)
		}

		clockMu.Lock()
		now = now.Add(-24 * time.Hour)
		clockMu.Unlock()

		h.writeJSON(req1)
		var replayErr pooledErrorResponse
		_ = json.Unmarshal(h.readFrame(), &replayErr)
		if replayErr.OK || replayErr.Code != readerwire.CodeReplay {
			t.Fatalf("expected replay error, got %+v", replayErr)
		}
		if err := h.waitExit(); err == nil {
			t.Fatal("expected guest to fail closed on replay")
		}
	})

	t.Run("oversized frame header fails closed", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		h := startPooledHarness(t, pub, priv, rec, PooledGuestConfig{TmpDir: tmp})
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], readerwire.MaxV2RequestFrameBytes+1)
		_, _ = h.inW.Write(hdr[:])
		if err := h.waitExit(); !errors.Is(err, readerwire.ErrMessageTooLong) {
			t.Fatalf("expected ErrMessageTooLong, got %v", err)
		}
	})
}
