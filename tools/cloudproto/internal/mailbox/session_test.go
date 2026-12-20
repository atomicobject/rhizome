package mailbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const testOAEPFixtureLabel = "rhizome-cloudproto-test-envelope-v1"

type fakeGuest struct {
	vault          string
	issuerPub      ed25519.PublicKey
	vaultKey       [32]byte
	handles        map[string][]byte
	queryToHandles map[string][]string

	rsaPriv *rsa.PrivateKey
	pubDER  []byte
	pubHash [32]byte

	state           string
	attestNonce     [32]byte
	binding         readerwire.SessionBinding
	chalEnvHash     [32]byte
	keys            readerwire.SessionKeys
	activeChallenge [32]byte
	lastSeq         uint64
	lastCtrlSeq     uint64
	expectedCTLen   uint64
	expectedCTHash  [32]byte
	pendingCT       []byte
	now             func() time.Time
}

func newFakeGuest(t *testing.T, vault string, issuerPub ed25519.PublicKey, vaultKey [32]byte, notes map[string][]byte) *fakeGuest {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa keygen: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal rsa pub: %v", err)
	}
	g := &fakeGuest{
		vault:          vault,
		issuerPub:      issuerPub,
		vaultKey:       vaultKey,
		handles:        make(map[string][]byte, len(notes)),
		queryToHandles: make(map[string][]string, len(notes)),
		rsaPriv:        priv,
		pubDER:         pubDER,
		pubHash:        sha256.Sum256(pubDER),
		state:          "init",
		now:            time.Now,
	}
	i := 0
	for q, body := range notes {
		h := fmt.Sprintf("n_%04d", i)
		g.handles[h] = append([]byte(nil), body...)
		g.queryToHandles[q] = []string{h}
		i++
	}
	return g
}

func (g *fakeGuest) exchange(_ context.Context, raw []byte) ([]byte, error) {
	fields, err := decodeJSONObjectMap(raw)
	if err != nil {
		return nil, err
	}
	op, _ := decodeFieldString(fields, "op")
	switch op {
	case readerwire.OpAttest:
		if g.state != "init" {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_state"})
		}
		nonce, err := decodeExactB64Field(fields, "nonce", 32)
		if err != nil {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_request"})
		}
		copy(g.attestNonce[:], nonce)
		doc, _ := marshalCompactJSON(map[string]any{
			"test_only":  true,
			"nonce":      base64.StdEncoding.EncodeToString(nonce),
			"public_key": base64.StdEncoding.EncodeToString(g.pubDER),
		})
		g.state = "attested"
		return marshalCompactJSON(map[string]any{
			"v":          1,
			"op":         op,
			"ok":         true,
			"document":   base64.StdEncoding.EncodeToString(doc),
			"public_key": base64.StdEncoding.EncodeToString(g.pubDER),
		})

	case readerwire.OpChallenge:
		if g.state != "attested" {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_state"})
		}
		env, _ := decodeStrictB64Field(fields, "envelope", readerwire.MaxEnvelopeBytes)
		sig, _ := decodeExactB64Field(fields, "signature", ed25519.SignatureSize)
		run, _ := decodeFieldString(fields, "run")
		vault, _ := decodeFieldString(fields, "vault")
		rev, _ := decodeFieldString(fields, "revision")
		lease, _ := decodeFieldString(fields, "lease")
		sid, _ := decodeFieldString(fields, "session_id")
		gen, _ := decodeFieldExactUint64(fields, "generation")
		g.binding = readerwire.SessionBinding{
			Run: run, Vault: vault, Revision: rev, Lease: lease, Generation: gen, SessionID: sid,
		}
		g.chalEnvHash = sha256.Sum256(env)
		transcript := readerwire.ChallengeTranscript(readerwire.ChallengeParams{
			SessionBinding:        g.binding,
			RecipientKeyHash:      g.pubHash,
			ChallengeEnvelopeHash: g.chalEnvHash,
			AttestNonce:           g.attestNonce,
		})
		if !ed25519.Verify(g.issuerPub, transcript, sig) {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "unauthorized"})
		}
		secretSlice, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, g.rsaPriv, env, []byte(testOAEPFixtureLabel))
		if err != nil || len(secretSlice) != 32 {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "recipient_error"})
		}
		var secret [32]byte
		copy(secret[:], secretSlice)
		transHash := sha256.Sum256(transcript)
		keys, err := readerwire.DeriveSessionKeys(secret, transHash)
		if err != nil {
			return nil, err
		}
		g.keys = keys
		_, _ = rand.Read(g.activeChallenge[:])
		proof := readerwire.ComputeProof(keys.ProofKey, transHash, g.activeChallenge)
		g.state = "challenged"
		return marshalCompactJSON(map[string]any{
			"v":               1,
			"op":              op,
			"ok":              true,
			"proof":           base64.StdEncoding.EncodeToString(proof[:]),
			"guest_challenge": base64.StdEncoding.EncodeToString(g.activeChallenge[:]),
		})

	case readerwire.OpOpen:
		if g.state != "challenged" {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_state"})
		}
		g.expectedCTLen, _ = decodeFieldExactUint64(fields, "ciphertext_len")
		ctHex, _ := decodeFieldString(fields, "ciphertext_sha256")
		ctHash, _ := readerwire.DecodeHex32(ctHex)
		g.expectedCTHash = ctHash
		chunk, _ := decodeStrictB64Field(fields, "chunk", MaxChunkBytes)
		g.pendingCT = append([]byte(nil), chunk...)
		if uint64(len(g.pendingCT)) < g.expectedCTLen {
			g.state = "loading"
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": true, "done": false, "received": len(g.pendingCT)})
		}
		return g.finishOpen(op)

	case readerwire.OpOpenChunk:
		if g.state != "loading" {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_state"})
		}
		off, _ := decodeFieldExactUint64(fields, "offset")
		chunk, _ := decodeStrictB64Field(fields, "chunk", MaxChunkBytes)
		if off != uint64(len(g.pendingCT)) {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_request"})
		}
		g.pendingCT = append(g.pendingCT, chunk...)
		if uint64(len(g.pendingCT)) < g.expectedCTLen {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": true, "done": false, "received": len(g.pendingCT)})
		}
		return g.finishOpen(op)

	case readerwire.OpNonce:
		ctrlSeq, _ := decodeFieldExactUint64(fields, "ctrl_seq")
		if ctrlSeq <= g.lastCtrlSeq {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "replay"})
		}
		nonceSlice, _ := decodeExactB64Field(fields, "nonce", 12)
		ct, _ := decodeStrictB64Field(fields, "ciphertext", 4096)
		var nonce [12]byte
		copy(nonce[:], nonceSlice)
		plain, err := readerwire.OpenAESGCM(g.keys.C2GKey, nonce, ct, readerwire.NonceReqAAD(g.binding, ctrlSeq))
		if err != nil {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "unauthorized"})
		}
		inner, _ := decodeJSONObjectMap(plain)
		cnSlice, _ := decodeExactB64Field(inner, "client_nonce", 16)
		var cn [16]byte
		copy(cn[:], cnSlice)
		g.lastCtrlSeq = ctrlSeq
		_, _ = rand.Read(g.activeChallenge[:])
		var rn [12]byte
		_, _ = rand.Read(rn[:])
		respPlain, _ := marshalCompactJSON(map[string]any{
			"next_challenge": base64.StdEncoding.EncodeToString(g.activeChallenge[:]),
		})
		sealed, _ := readerwire.SealAESGCM(g.keys.G2CKey, rn, respPlain, readerwire.NonceRespAAD(g.binding, ctrlSeq, cn))
		return marshalCompactJSON(map[string]any{
			"v": 1, "op": op, "ok": true, "lease": g.binding.Lease,
			"session_id": g.binding.SessionID, "ctrl_seq": ctrlSeq,
			"nonce": base64.StdEncoding.EncodeToString(rn[:]), "ciphertext": base64.StdEncoding.EncodeToString(sealed),
		})

	case readerwire.OpRequest:
		seq, _ := decodeFieldExactUint64(fields, "seq")
		if seq <= g.lastSeq {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "replay"})
		}
		nonceSlice, _ := decodeExactB64Field(fields, "nonce", 12)
		ct, _ := decodeStrictB64Field(fields, "ciphertext", 64<<10)
		var nonce [12]byte
		copy(nonce[:], nonceSlice)
		plain, err := readerwire.OpenAESGCM(g.keys.C2GKey, nonce, ct, readerwire.RequestAAD(g.binding, seq))
		if err != nil {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "unauthorized"})
		}
		var req innerReqPlain
		if err := decodeStrictJSON(plain, &req); err != nil {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_request"})
		}
		gc, _ := base64.StdEncoding.DecodeString(req.Grant.GuestChallenge)
		if !bytes.Equal(gc, g.activeChallenge[:]) {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "replay"})
		}
		if g.now().UnixMilli() > req.Grant.ExpiresAtMS {
			return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "grant_expired"})
		}
		g.lastSeq = seq
		_, _ = rand.Read(g.activeChallenge[:])
		reply := map[string]any{
			"next_challenge": base64.StdEncoding.EncodeToString(g.activeChallenge[:]),
			"query_ms":       0.25,
		}
		switch req.Grant.Operation {
		case readerwire.ActionSearch:
			ids := g.queryToHandles[req.Value]
			if ids == nil {
				ids = []string{}
			}
			reply["ok"] = true
			reply["revision"] = g.binding.Revision
			reply["ids"] = ids
		case readerwire.ActionRead:
			if body, ok := g.handles[req.Value]; ok {
				reply["ok"] = true
				reply["revision"] = g.binding.Revision
				reply["body"] = base64.StdEncoding.EncodeToString(body)
			} else {
				reply["ok"] = false
				reply["code"] = readerwire.CodeStaleHandle
			}
		default:
			reply["ok"] = false
			reply["code"] = readerwire.CodeInvalidRequest
		}
		var rn [12]byte
		_, _ = rand.Read(rn[:])
		reqDigest, _ := readerwire.DecodeHex32(req.Grant.RequestDigest)
		reqNonceSlice, _ := base64.StdEncoding.DecodeString(req.Grant.RequestNonce)
		var reqNonce [16]byte
		copy(reqNonce[:], reqNonceSlice)
		replyPlain, _ := marshalCompactJSON(reply)
		sealed, _ := readerwire.SealAESGCM(g.keys.G2CKey, rn, replyPlain, readerwire.ResponseAAD(g.binding, seq, reqDigest, reqNonce))
		return marshalCompactJSON(map[string]any{
			"v": 1, "op": op, "ok": true, "lease": g.binding.Lease,
			"session_id": g.binding.SessionID, "seq": seq,
			"nonce": base64.StdEncoding.EncodeToString(rn[:]), "ciphertext": base64.StdEncoding.EncodeToString(sealed),
		})
	default:
		return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "invalid_request"})
	}
}

func (g *fakeGuest) finishOpen(op string) ([]byte, error) {
	if sha256.Sum256(g.pendingCT) != g.expectedCTHash {
		return marshalCompactJSON(map[string]any{"v": 1, "op": op, "ok": false, "code": "snapshot_error"})
	}
	_, _ = rand.Read(g.activeChallenge[:])
	var rn [12]byte
	_, _ = rand.Read(rn[:])
	ackPlain, _ := marshalCompactJSON(map[string]any{
		"next_challenge": base64.StdEncoding.EncodeToString(g.activeChallenge[:]),
		"open_ms":        3.5,
		"peak_rss_kib":   24576,
	})
	sealed, _ := readerwire.SealAESGCM(g.keys.G2CKey, rn, ackPlain, readerwire.OpenAckAAD(g.binding, g.expectedCTHash))
	g.state = "ready"
	return marshalCompactJSON(map[string]any{
		"v": 1, "op": op, "ok": true, "done": true,
		"nonce": base64.StdEncoding.EncodeToString(rn[:]), "ciphertext": base64.StdEncoding.EncodeToString(sealed),
	})
}

func makeTestAttest(seen map[[32]byte]struct{}) AttestFunc {
	return func(_ context.Context, nonce, document, publicKey []byte) error {
		fields, err := decodeJSONObjectMap(document)
		if err != nil {
			return err
		}
		testOnly, ok := decodeFieldBool(fields, "test_only")
		if !ok || !testOnly {
			return fmt.Errorf("%w: not a test_only document", ErrAuthentication)
		}
		docNonce, err := decodeExactB64Field(fields, "nonce", 32)
		if err != nil || !bytes.Equal(docNonce, nonce) {
			return fmt.Errorf("%w: attestation nonce mismatch", ErrAuthentication)
		}
		docPub, err := decodeStrictB64Field(fields, "public_key", readerwire.MaxPublicKeyBytes)
		if err != nil || !bytes.Equal(docPub, publicKey) {
			return fmt.Errorf("%w: attestation public_key mismatch", ErrAuthentication)
		}
		if seen != nil {
			fp := sha256.Sum256(publicKey)
			if _, dup := seen[fp]; dup {
				return fmt.Errorf("%w: repeated recipient public key", ErrAuthentication)
			}
			seen[fp] = struct{}{}
		}
		return nil
	}
}

func makeTestWrap(vaultKey [32]byte, record *[][]byte) WrapFunc {
	return func(_ context.Context, document, challenge []byte) ([]byte, error) {
		if record != nil {
			var cp []byte
			if challenge != nil {
				cp = append([]byte(nil), challenge...)
			}
			*record = append(*record, cp)
		}
		fields, err := decodeJSONObjectMap(document)
		if err != nil {
			return nil, err
		}
		testOnly, ok := decodeFieldBool(fields, "test_only")
		if !ok || !testOnly {
			return nil, fmt.Errorf("%w: not a test_only document", ErrAuthentication)
		}
		pubDER, err := decodeStrictB64Field(fields, "public_key", readerwire.MaxPublicKeyBytes)
		if err != nil {
			return nil, err
		}
		parsed, err := x509.ParsePKIXPublicKey(pubDER)
		if err != nil {
			return nil, err
		}
		pub, ok := parsed.(*rsa.PublicKey)
		if !ok {
			return nil, ErrAuthentication
		}
		payload := vaultKey[:]
		if challenge != nil {
			payload = challenge
		}
		return rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, payload, []byte(testOAEPFixtureLabel))
	}
}

func noopAuth(context.Context) error { return nil }

func TestSessionValidationAndStateGuards(t *testing.T) {
	t.Parallel()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []SessionConfig{
		{Vault: "../bad", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv},
		{Vault: "alpha", Revision: "", Run: "run1", Generation: 1, SigningKey: priv},
		{Vault: "alpha", Revision: "r1", Run: "bad/run", Generation: 1, SigningKey: priv},
		{Vault: "alpha", Revision: "r1", Run: "run1", Lease: "..", Generation: 1, SigningKey: priv},
		{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: ed25519.PrivateKey{1, 2, 3}},
		{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv, GrantTTL: -time.Second},
		{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv, GrantTTL: 6 * time.Minute},
		{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv, ChunkSize: MaxChunkBytes + 1},
	} {
		if _, err := NewSession(cfg); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %+v, got %v", cfg, err)
		}
	}

	sess, err := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, err := sess.Request(context.Background(), func(_ context.Context, b []byte) ([]byte, error) { return b, nil }, "u1", "search", "q", noopAuth); !errors.Is(err, ErrState) {
		t.Fatalf("expected ErrState before Start, got %v", err)
	}
	if err := sess.Start(context.Background(), nil, makeTestAttest(nil), makeTestWrap([32]byte{}, nil), []byte("x"), noopAuth); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for nil exchange, got %v", err)
	}
	if err := sess.Start(context.Background(), func(_ context.Context, b []byte) ([]byte, error) { return b, nil }, makeTestAttest(nil), makeTestWrap([32]byte{}, nil), nil, noopAuth); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty ciphertext, got %v", err)
	}
}

func TestSessionAuthorizationAtEveryStartAndRequestCheckpoint(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	ct := bytes.Repeat([]byte("synthetic-sealed-ciphertext-"), 500)
	notes := map[string][]byte{"q_alpha": []byte("# Alpha\n\nsecret body\n")}

	for failAt := 1; failAt <= 6; failAt++ {
		t.Run(fmt.Sprintf("start_checkpoint_%d", failAt), func(t *testing.T) {
			guest := newFakeGuest(t, "alpha", pub, vaultKey, notes)
			sess, err := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv})
			if err != nil {
				t.Fatal(err)
			}
			var wrapCalls [][]byte
			var exchangeCalls, authCalls int
			ex := func(ctx context.Context, req []byte) ([]byte, error) {
				exchangeCalls++
				return guest.exchange(ctx, req)
			}
			auth := func(context.Context) error {
				authCalls++
				if authCalls == failAt {
					return hosted.ErrDenied
				}
				return nil
			}
			err = sess.Start(context.Background(), ex, makeTestAttest(nil), makeTestWrap(vaultKey, &wrapCalls), ct, auth)
			if !errors.Is(err, hosted.ErrDenied) {
				t.Fatalf("checkpoint %d: expected ErrDenied, got %v", failAt, err)
			}
			if sess.Ready() {
				t.Fatalf("checkpoint %d: session must not be ready", failAt)
			}
			if failAt == 1 && exchangeCalls != 0 {
				t.Fatalf("checkpoint 1 must make 0 exchanges, got %d", exchangeCalls)
			}
			if failAt <= 4 {
				for _, c := range wrapCalls {
					if c == nil {
						t.Fatalf("checkpoint %d must not call wrap(doc, nil)", failAt)
					}
				}
			}
		})
	}

	guest := newFakeGuest(t, "alpha", pub, vaultKey, notes)
	sess, err := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Start(context.Background(), guest.exchange, makeTestAttest(nil), makeTestWrap(vaultKey, nil), ct, noopAuth); err != nil {
		t.Fatalf("Start: %v", err)
	}
	reqAuthCalls := 0
	_, err = sess.Request(context.Background(), guest.exchange, "u1", "search", "q_alpha", func(context.Context) error {
		reqAuthCalls++
		if reqAuthCalls == 2 {
			return hosted.ErrDenied
		}
		return nil
	})
	if !errors.Is(err, hosted.ErrDenied) || reqAuthCalls != 2 {
		t.Fatalf("expected post-receive denial on call 2, got err=%v calls=%d", err, reqAuthCalls)
	}
}

func TestSessionTamperedProofBlocksVaultKeyWrap(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	ct := bytes.Repeat([]byte("sealed-"), 100)
	guest := newFakeGuest(t, "alpha", pub, vaultKey, map[string][]byte{"q": []byte("body")})
	sess, err := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv})
	if err != nil {
		t.Fatal(err)
	}

	var wrapCalls [][]byte
	tamper := func(ctx context.Context, req []byte) ([]byte, error) {
		resp, err := guest.exchange(ctx, req)
		if err != nil {
			return nil, err
		}
		var doc map[string]any
		_ = json.Unmarshal(resp, &doc)
		if doc["op"] == "challenge" && doc["ok"] == true {
			proof, _ := base64.StdEncoding.DecodeString(doc["proof"].(string))
			proof[0] ^= 0xff
			doc["proof"] = base64.StdEncoding.EncodeToString(proof)
			return marshalCompactJSON(doc)
		}
		return resp, nil
	}

	err = sess.Start(context.Background(), tamper, makeTestAttest(nil), makeTestWrap(vaultKey, &wrapCalls), ct, noopAuth)
	if !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication, got %v", err)
	}
	if len(wrapCalls) != 1 || wrapCalls[0] == nil {
		t.Fatalf("expected only challenge wrap, got %d calls (first=%v)", len(wrapCalls), wrapCalls)
	}
}

func TestSessionDuplicateStartAndConcurrentRequests(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	ct := bytes.Repeat([]byte("chunked-ciphertext-"), 500)
	wantBody := []byte("# Alpha Note\n\nsecret body\n")
	guest := newFakeGuest(t, "alpha", pub, vaultKey, map[string][]byte{"q_alpha": wantBody})
	sess, err := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv, ChunkSize: 2048})
	if err != nil {
		t.Fatal(err)
	}

	var okCount, stateErrCount atomic.Int32
	startGate := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			err := sess.Start(context.Background(), guest.exchange, makeTestAttest(nil), makeTestWrap(vaultKey, nil), ct, noopAuth)
			switch {
			case err == nil:
				okCount.Add(1)
			case errors.Is(err, ErrState):
				stateErrCount.Add(1)
			default:
				t.Errorf("unexpected start err: %v", err)
			}
		}()
	}
	close(startGate)
	wg.Wait()
	if okCount.Load() != 1 || stateErrCount.Load() != 3 {
		t.Fatalf("expected 1 ok and 3 ErrState, got ok=%d state=%d", okCount.Load(), stateErrCount.Load())
	}
	if sess.PeakRSSKiB() != 24576 || sess.OpenDuration() != 3500*time.Microsecond {
		t.Fatalf("unexpected open metrics rss=%d open=%v", sess.PeakRSSKiB(), sess.OpenDuration())
	}

	reqGate := make(chan struct{})
	var bodyCount atomic.Int32
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-reqGate
			for range 5 {
				sr, err := sess.Request(context.Background(), guest.exchange, "u1", "search", "q_alpha", noopAuth)
				if err != nil || len(sr.Handles) != 1 {
					t.Errorf("search failed: handles=%v err=%v", sr.Handles, err)
					return
				}
				rr, err := sess.Request(context.Background(), guest.exchange, "u1", "read", sr.Handles[0], noopAuth)
				if err != nil || !bytes.Equal(rr.Body, wantBody) {
					t.Errorf("read failed: len=%d err=%v", len(rr.Body), err)
					return
				}
				bodyCount.Add(1)
			}
		}()
	}
	close(reqGate)
	wg.Wait()
	if bodyCount.Load() != 20 || sess.Sequence() != 40 {
		t.Fatalf("expected 20 reads and seq=40, got bodies=%d seq=%d", bodyCount.Load(), sess.Sequence())
	}
}

func TestSessionStaleReplyNonceRecoveryDeadlineAndStaleHandle(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	ct := bytes.Repeat([]byte("sealed-"), 128)
	now := time.Unix(1700000000, 0)
	guest := newFakeGuest(t, "alpha", pub, vaultKey, map[string][]byte{"q_alpha": []byte("note-body")})
	guest.now = func() time.Time { return now }

	sess, err := NewSession(SessionConfig{
		Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv,
		GrantTTL: 5 * time.Second, Clock: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Start(context.Background(), guest.exchange, makeTestAttest(nil), makeTestWrap(vaultKey, nil), ct, noopAuth); err != nil {
		t.Fatal(err)
	}

	var captured []byte
	captureEx := func(ctx context.Context, req []byte) ([]byte, error) {
		resp, err := guest.exchange(ctx, req)
		if err == nil {
			captured = append([]byte(nil), resp...)
		}
		return resp, err
	}
	sr, err := sess.Request(context.Background(), captureEx, "u1", "search", "q_alpha", noopAuth)
	if err != nil || len(sr.Handles) != 1 || sr.Handles[0] != "n_0000" {
		t.Fatalf("initial search failed: %v %v", sr, err)
	}

	if _, err := sess.Request(context.Background(), func(context.Context, []byte) ([]byte, error) { return captured, nil }, "u1", "search", "q_alpha", noopAuth); !errors.Is(err, ErrStaleReply) || !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrStaleReply/ErrAuthentication on replayed reply, got %v", err)
	}

	tamperEx := func(ctx context.Context, req []byte) ([]byte, error) {
		resp, err := guest.exchange(ctx, req)
		if err != nil {
			return nil, err
		}
		var doc map[string]any
		_ = json.Unmarshal(resp, &doc)
		if doc["op"] == "request" && doc["ok"] == true {
			rawCT, _ := base64.StdEncoding.DecodeString(doc["ciphertext"].(string))
			rawCT[len(rawCT)-1] ^= 0x01
			doc["ciphertext"] = base64.StdEncoding.EncodeToString(rawCT)
			return marshalCompactJSON(doc)
		}
		return resp, nil
	}
	if _, err := sess.Request(context.Background(), tamperEx, "u1", "search", "q_alpha", noopAuth); !errors.Is(err, ErrStaleReply) {
		t.Fatalf("expected ErrStaleReply on tampered tag, got %v", err)
	}

	var nonceCalls int
	countingEx := func(ctx context.Context, req []byte) ([]byte, error) {
		if bytes.Contains(req, []byte(`"op":"nonce"`)) {
			nonceCalls++
		}
		return guest.exchange(ctx, req)
	}
	sr, err = sess.Request(context.Background(), countingEx, "u1", "search", "q_alpha", noopAuth)
	if err != nil || len(sr.Handles) != 1 || nonceCalls != 1 {
		t.Fatalf("expected automatic nonce recovery (nonceCalls=1), got sr=%v nonceCalls=%d err=%v", sr, nonceCalls, err)
	}

	if _, err := sess.Request(context.Background(), countingEx, "u1", "read", "n_stale_old", noopAuth); !errors.Is(err, ErrStaleHandle) {
		t.Fatalf("expected ErrStaleHandle, got %v", err)
	}
	sr, err = sess.Request(context.Background(), countingEx, "u1", "search", "q_alpha", noopAuth)
	if err != nil || len(sr.Handles) != 1 || nonceCalls != 1 {
		t.Fatalf("stale_handle must preserve next_challenge without extra nonce call: sr=%v nonceCalls=%d err=%v", sr, nonceCalls, err)
	}

	slowEx := func(ctx context.Context, req []byte) ([]byte, error) {
		resp, err := guest.exchange(ctx, req)
		now = now.Add(6 * time.Second)
		return resp, err
	}
	if _, err := sess.Request(context.Background(), slowEx, "u1", "search", "q_alpha", noopAuth); !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("expected ErrGrantExpired when clock passes deadline, got %v", err)
	}
}

func TestSessionHostileOuterFramesRejected(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	ct := bytes.Repeat([]byte("sealed-"), 64)

	cases := []struct {
		name    string
		reply   string
		wantErr error
	}{
		{"wrong_version", `{"v":2,"op":"attest","ok":true}`, ErrStaleReply},
		{"string_version", `{"v":"1","op":"attest","ok":true}`, ErrStaleReply},
		{"wrong_op", `{"v":1,"op":"request","ok":true}`, ErrStaleReply},
		{"missing_ok", `{"v":1,"op":"attest"}`, ErrAuthentication},
		{"null_ok", `{"v":1,"op":"attest","ok":null}`, ErrAuthentication},
		{"non_bool_ok", `{"v":1,"op":"attest","ok":"true"}`, ErrAuthentication},
		{"trailing_tokens", `{"v":1,"op":"attest","ok":true}{}`, ErrAuthentication},
		{"guest_error_code", `{"v":1,"op":"attest","ok":false,"code":"recipient_error"}`, ErrProtocol},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sess, err := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "run1", Generation: 1, SigningKey: priv})
			if err != nil {
				t.Fatal(err)
			}
			err = sess.Start(
				context.Background(),
				func(context.Context, []byte) ([]byte, error) { return []byte(tc.reply), nil },
				makeTestAttest(nil),
				makeTestWrap(vaultKey, nil),
				ct,
				noopAuth,
			)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s: want %v, got %v", tc.name, tc.wantErr, err)
			}
			if tc.name == "guest_error_code" {
				var gErr *GuestError
				if !errors.As(err, &gErr) || gErr.Code != "recipient_error" {
					t.Fatalf("expected GuestError{recipient_error}, got %v", err)
				}
			}
		})
	}
	_ = pub

	if _, err := decodeReadBody(map[string]json.RawMessage{"body": json.RawMessage("null")}); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication on null read body, got %v", err)
	}
	if _, err := decodeSearchIDs(map[string]json.RawMessage{"ids": json.RawMessage("null")}); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication on null search ids, got %v", err)
	}
	if _, err := decodeSearchIDs(map[string]json.RawMessage{"ids": json.RawMessage(`["n1",""]`)}); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication on empty search id, got %v", err)
	}
	if _, _, err := decodeOptionalPositiveInt64(map[string]json.RawMessage{"peak_rss_kib": json.RawMessage("0")}, "peak_rss_kib"); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication on zero peak_rss_kib, got %v", err)
	}
	if _, _, err := decodeOptionalNonNegFloat64(map[string]json.RawMessage{"open_ms": json.RawMessage("-0.1")}, "open_ms"); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication on negative open_ms, got %v", err)
	}
}

func TestSessionInProcessRealConfidentialGuestInterop(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	recPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	recPubDER, _ := x509.MarshalPKIXPublicKey(&recPriv.PublicKey)

	rec := &inProcessTestRecipient{priv: recPriv, pubDER: recPubDER}
	guest, err := confidential.NewGuest(confidential.GuestConfig{
		Vault:         "alpha",
		Issuer:        pub,
		Recipient:     rec,
		TmpDir:        t.TempDir(),
		VerifyScratch: func(string) error { return nil },
		MaxChunkBytes: 4096,
	})
	if err != nil {
		t.Fatalf("confidential.NewGuest: %v", err)
	}
	defer func() { _ = guest.Close() }()

	ct := bytes.Repeat([]byte("not-an-rcsp-snapshot-payload-"), 400)
	sess, err := NewSession(SessionConfig{
		Vault: "alpha", Revision: "r1", Run: "inproc-1", Generation: 7, SigningKey: priv, ChunkSize: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	var seen = make(map[[32]byte]struct{})
	err = sess.Start(context.Background(), guest.HandleLine, makeTestAttest(seen), makeTestWrap(vaultKey, nil), ct, noopAuth)
	var gErr *GuestError
	if !errors.As(err, &gErr) || gErr.Code != readerwire.CodeSnapshotError {
		t.Fatalf("expected real confidential.Guest to verify handshake/chunks and reject fake ciphertext with snapshot_error, got %v", err)
	}
	if len(seen) != 1 || hex.EncodeToString(sha256Sum(recPubDER)) == "" {
		t.Fatalf("expected recipient attestation callback to run once")
	}
}

func sha256Sum(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

type inProcessTestRecipient struct {
	priv   *rsa.PrivateKey
	pubDER []byte
}

func (r *inProcessTestRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	doc, err := marshalCompactJSON(map[string]any{
		"test_only":  true,
		"nonce":      base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key": base64.StdEncoding.EncodeToString(r.pubDER),
	})
	return doc, r.pubDER, err
}

func (r *inProcessTestRecipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.priv, envelope, []byte(testOAEPFixtureLabel))
	if err != nil || len(plain) != 32 {
		return [32]byte{}, errors.New("unwrap failed")
	}
	var out [32]byte
	copy(out[:], plain)
	return out, nil
}

func (r *inProcessTestRecipient) Close() error { return nil }
