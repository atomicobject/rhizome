package readerclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

type fakeGuestConfig struct {
	issuerPub        ed25519.PublicKey
	vaultKey         [32]byte
	notes            map[string][]byte
	tamperProof      bool
	swapAttestPub    bool
	rejectOpenEarly  bool
	tamperReplySeq   uint64
	duplicateReply   uint64
	wrongRevisionSeq uint64
	reorderPair      [2]uint64
	beforeExec       func(seq uint64, op, value string, cancelCh <-chan struct{})
}

type fakePooledGuest struct {
	conn     net.Conn
	cfg      fakeGuestConfig
	writeMu  sync.Mutex
	rsaPriv  *rsa.PrivateKey
	pubDER   []byte
	pubHash  [32]byte
	assignCh [32]byte

	handles       map[string][]byte
	queryToHandle map[string][]string

	cancelMu sync.Mutex
	cancels  map[uint64]chan struct{}

	reorderReady chan struct{}
	done         chan struct{}
}

func startFakePooledGuest(t *testing.T, cfg fakeGuestConfig) (net.Conn, *fakePooledGuest) {
	t.Helper()
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&rsaPriv.PublicKey)
	if err != nil {
		t.Fatalf("marshal rsa spki: %v", err)
	}
	pubHash := sha256.Sum256(pubDER)
	var assignCh [32]byte
	_, _ = rand.Read(assignCh[:])

	clientConn, guestConn := net.Pipe()
	handles := make(map[string][]byte, len(cfg.notes))
	queryToHandle := make(map[string][]string, len(cfg.notes))
	keys := make([]string, 0, len(cfg.notes))
	for k := range cfg.notes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, q := range keys {
		h := "n_" + hex.EncodeToString([]byte{byte(i >> 8), byte(i)})
		handles[h] = cfg.notes[q]
		queryToHandle[q] = []string{h}
	}

	g := &fakePooledGuest{
		conn:          guestConn,
		cfg:           cfg,
		rsaPriv:       rsaPriv,
		pubDER:        pubDER,
		pubHash:       pubHash,
		assignCh:      assignCh,
		handles:       handles,
		queryToHandle: queryToHandle,
		cancels:       make(map[uint64]chan struct{}),
		reorderReady:  make(chan struct{}),
		done:          make(chan struct{}),
	}
	go g.serve()
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = guestConn.Close()
		<-g.done
	})
	return clientConn, g
}

func (g *fakePooledGuest) send(obj any) error {
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	return writeJSONFrame(g.conn, obj)
}

func (g *fakePooledGuest) serve() {
	defer close(g.done)
	defer g.conn.Close()

	if err := g.send(map[string]any{
		"v":           2,
		"op":          "hello",
		"ok":          true,
		"fingerprint": hex.EncodeToString(g.pubHash[:]),
		"challenge":   hex.EncodeToString(g.assignCh[:]),
	}); err != nil {
		return
	}

	assignObj, err := readJSONObject(g.conn, MaxControlFrameBytes)
	if err != nil {
		return
	}
	run, _ := assignObj.reqString("run")
	vault, _ := assignObj.reqString("vault")
	rev, _ := assignObj.reqString("revision")
	lease, _ := assignObj.reqString("lease")
	gen, _ := assignObj.reqUint64("generation")
	sessionID, _ := assignObj.reqString("session_id")
	attestNonceSlice, err := assignObj.reqBase64Exact("attest_nonce", 32)
	if err != nil {
		return
	}
	sigBytes, err := assignObj.reqBase64Exact("signature", ed25519.SignatureSize)
	if err != nil {
		return
	}
	var attestNonce [32]byte
	copy(attestNonce[:], attestNonceSlice)
	binding := readerwire.SessionBinding{
		Run: run, Vault: vault, Revision: rev, Lease: lease, Generation: gen, SessionID: sessionID,
	}
	assignTr := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
		SessionBinding:      binding,
		RecipientKeyHash:    g.pubHash,
		AssignmentChallenge: g.assignCh,
		AttestNonce:         attestNonce,
	})
	if !ed25519.Verify(g.cfg.issuerPub, assignTr, sigBytes) {
		_ = g.send(map[string]any{"v": 2, "op": "assign", "ok": false, "code": "unauthorized"})
		return
	}

	pubOut := g.pubDER
	if g.cfg.swapAttestPub {
		other, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return
		}
		pubOut, _ = x509.MarshalPKIXPublicKey(&other.PublicKey)
	}
	modelKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return
	}
	attestNonce = readerwire.ModelAttestNonceV2(assignTr, modelKey)
	pcr16, _ := ExpectedTestPCR16(run, vault)
	doc, _ := json.Marshal(map[string]any{
		"test_only":    true,
		"pooled":       true,
		"nonce":        base64.StdEncoding.EncodeToString(attestNonce[:]),
		"public_key":   base64.StdEncoding.EncodeToString(pubOut),
		"run":          run,
		"vault":        vault,
		"pcr16":        pcr16,
		"pcr16_locked": true,
	})
	if err := g.send(map[string]any{
		"v":                2,
		"op":               "assign",
		"ok":               true,
		"document":         base64.StdEncoding.EncodeToString(doc),
		"public_key":       base64.StdEncoding.EncodeToString(pubOut),
		"model_public_key": base64.StdEncoding.EncodeToString(modelKey),
	}); err != nil {
		return
	}

	chalObj, err := readJSONObject(g.conn, MaxControlFrameBytes)
	if err != nil {
		return
	}
	chalEnv, err := chalObj.reqBase64("envelope", readerwire.MaxEnvelopeBytes)
	if err != nil {
		return
	}
	chalSig, err := chalObj.reqBase64Exact("signature", ed25519.SignatureSize)
	if err != nil {
		return
	}
	chalEnvHash := sha256.Sum256(chalEnv)
	chalTr := readerwire.ChallengeTranscriptV2(readerwire.ChallengeParamsV2{
		SessionBinding:        binding,
		RecipientKeyHash:      g.pubHash,
		AssignmentChallenge:   g.assignCh,
		AttestNonce:           attestNonce,
		ChallengeEnvelopeHash: chalEnvHash,
	})
	if !ed25519.Verify(g.cfg.issuerPub, chalTr, chalSig) {
		_ = g.send(map[string]any{"v": 2, "op": "challenge", "ok": false, "code": "unauthorized"})
		return
	}
	secretSlice, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, g.rsaPriv, chalEnv, []byte(testEnvelopeLabel))
	if err != nil || len(secretSlice) != 32 {
		return
	}
	var secret [32]byte
	copy(secret[:], secretSlice)
	chalTransHash := sha256.Sum256(chalTr)
	keys, err := readerwire.DerivePooledSessionKeys(secret, chalTransHash)
	if err != nil {
		return
	}
	var hsNonce [32]byte
	_, _ = rand.Read(hsNonce[:])
	proof := readerwire.ComputeProofV2(keys.ProofKey, chalTransHash, hsNonce)
	if g.cfg.tamperProof {
		proof[0] ^= 0xFF
	}
	if err := g.send(map[string]any{
		"v":               2,
		"op":              "challenge",
		"ok":              true,
		"proof":           base64.StdEncoding.EncodeToString(proof[:]),
		"guest_challenge": base64.StdEncoding.EncodeToString(hsNonce[:]),
	}); err != nil {
		return
	}

	openObj, err := readJSONObject(g.conn, MaxControlFrameBytes)
	if err != nil {
		return
	}
	if g.cfg.rejectOpenEarly {
		_ = g.send(map[string]any{"v": 2, "op": "open", "ok": false, "code": "snapshot_error"})
		return
	}
	rawCT, err := readFrame(g.conn, MaxObjectBytes)
	if err != nil {
		return
	}
	ctHash := sha256.Sum256(rawCT)
	wantHashHex, _ := openObj.reqString("ciphertext_sha256")
	if hex.EncodeToString(ctHash[:]) != wantHashHex {
		_ = g.send(map[string]any{"v": 2, "op": "open", "ok": false, "code": "snapshot_error"})
		return
	}

	var sessionNonce [32]byte
	_, _ = rand.Read(sessionNonce[:])
	ackPlain, _ := json.Marshal(map[string]any{
		"session_nonce": base64.StdEncoding.EncodeToString(sessionNonce[:]),
		"open_ms":       1.25,
		"peak_rss_kib":  4096,
	})
	ackAAD := readerwire.OpenAckAADV2(binding, ctHash, hsNonce)
	ackCT, err := readerwire.SealAESGCM(keys.G2CKey, readerwire.DeriveDirectionalNonceV2(keys.G2CIV, dirG2CReply, 0), ackPlain, ackAAD)
	if err != nil {
		return
	}
	if err := g.send(map[string]any{
		"v":          2,
		"op":         "open",
		"ok":         true,
		"done":       true,
		"ciphertext": base64.StdEncoding.EncodeToString(ackCT),
	}); err != nil {
		return
	}

	seen := make(map[uint64]bool)
	var lastCancel uint64
	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		msg, err := readJSONObject(g.conn, MaxControlFrameBytes)
		if err != nil {
			return
		}
		op, _ := msg.reqString("op")
		if op == "cancel" {
			cseq, _ := msg.reqUint64("cancel_seq")
			if cseq <= lastCancel {
				_ = g.send(map[string]any{"v": 2, "op": "cancel", "ok": false, "code": "replay"})
				return
			}
			lastCancel = cseq
			ct, err := msg.reqBase64("ciphertext", 4096)
			if err != nil {
				return
			}
			cplain, err := readerwire.OpenAESGCM(
				keys.C2GKey,
				readerwire.DeriveDirectionalNonceV2(keys.C2GIV, dirC2GCancel, cseq),
				ct,
				readerwire.CancelAADV2(binding, cseq),
			)
			if err != nil {
				return
			}
			cobj, err := parseStrictJSONObject(cplain)
			if err != nil {
				return
			}
			target, _ := cobj.reqUint64("target_seq")
			g.cancelMu.Lock()
			ch := g.cancels[target]
			g.cancelMu.Unlock()
			if ch != nil {
				select {
				case <-ch:
				default:
					close(ch)
				}
			}
			continue
		}
		if op != "request" {
			_ = g.send(map[string]any{"v": 2, "op": op, "ok": false, "code": "invalid_state"})
			return
		}
		seq, _ := msg.reqUint64("seq")
		if seen[seq] {
			_ = g.send(map[string]any{"v": 2, "op": "request", "ok": false, "seq": seq, "code": "replay"})
			return
		}
		seen[seq] = true
		ct, err := msg.reqBase64("ciphertext", 64<<10)
		if err != nil {
			return
		}
		plain, err := readerwire.OpenAESGCM(
			keys.C2GKey,
			readerwire.DeriveDirectionalNonceV2(keys.C2GIV, dirC2GReq, seq),
			ct,
			readerwire.RequestAADV2(binding, seq),
		)
		if err != nil {
			return
		}
		var inner struct {
			Grant struct {
				Operation     string `json:"operation"`
				RequestDigest string `json:"request_digest"`
				RequestNonce  string `json:"request_nonce"`
			} `json:"grant"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal(plain, &inner); err != nil {
			return
		}
		cancelCh := make(chan struct{})
		g.cancelMu.Lock()
		g.cancels[seq] = cancelCh
		g.cancelMu.Unlock()

		wg.Add(1)
		go func(seq uint64, op, value, reqDigestHex, reqNonceB64 string, cancelCh chan struct{}) {
			defer wg.Done()
			defer func() {
				g.cancelMu.Lock()
				delete(g.cancels, seq)
				g.cancelMu.Unlock()
			}()
			g.runWorker(binding, keys, seq, op, value, reqDigestHex, reqNonceB64, cancelCh)
		}(seq, inner.Grant.Operation, inner.Value, inner.Grant.RequestDigest, inner.Grant.RequestNonce, cancelCh)
	}
}

func (g *fakePooledGuest) runWorker(
	binding readerwire.SessionBinding,
	keys readerwire.PooledSessionKeys,
	seq uint64,
	op, value, reqDigestHex, reqNonceB64 string,
	cancelCh <-chan struct{},
) {
	if g.cfg.beforeExec != nil {
		g.cfg.beforeExec(seq, op, value, cancelCh)
	}

	replyRev := binding.Revision
	if g.cfg.wrongRevisionSeq == seq {
		replyRev = "wrong-rev"
	}

	var reply map[string]any
	select {
	case <-cancelCh:
		reply = map[string]any{"ok": false, "code": "cancelled", "query_ms": 0.1}
	default:
		switch op {
		case readerwire.ActionModelTurn:
			// Exercise a valid encrypted reply without proof of the model key.
			reply = map[string]any{"ok": true, "revision": replyRev, "signature": base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))}
		case "search":
			switch value {
			case "__invalid_query__":
				reply = map[string]any{"ok": false, "code": "invalid_query", "query_ms": 0.1}
			case "__expired__":
				reply = map[string]any{"ok": false, "code": "grant_expired", "query_ms": 0.1}
			default:
				ids := g.queryToHandle[value]
				if ids == nil {
					ids = []string{}
				}
				reply = map[string]any{"ok": true, "revision": replyRev, "ids": ids, "query_ms": 0.2}
			}
		case "read":
			if body, ok := g.handles[value]; ok {
				reply = map[string]any{
					"ok":       true,
					"revision": replyRev,
					"body":     base64.StdEncoding.EncodeToString(body),
					"query_ms": 0.2,
				}
			} else {
				reply = map[string]any{"ok": false, "code": "stale_handle", "query_ms": 0.1}
			}
		default:
			reply = map[string]any{"ok": false, "code": "invalid_request"}
		}
	}

	reqDigest, _ := readerwire.DecodeHex32(reqDigestHex)
	reqNonceSlice, _ := readerwire.DecodeBase64Exact(reqNonceB64, 16)
	var reqNonce [16]byte
	copy(reqNonce[:], reqNonceSlice)

	replyPlain, _ := json.Marshal(reply)
	respAAD := readerwire.ResponseAADV2(binding, seq, reqDigest, reqNonce)
	sealed, err := readerwire.SealAESGCM(keys.G2CKey, readerwire.DeriveDirectionalNonceV2(keys.G2CIV, dirG2CReply, seq), replyPlain, respAAD)
	if err != nil {
		return
	}
	if g.cfg.tamperReplySeq == seq {
		sealed[len(sealed)-1] ^= 0x01
	}
	frame := map[string]any{
		"v":          2,
		"op":         "request",
		"ok":         true,
		"lease":      binding.Lease,
		"session_id": binding.SessionID,
		"seq":        seq,
		"ciphertext": base64.StdEncoding.EncodeToString(sealed),
	}
	if g.cfg.reorderPair[0] != 0 {
		holdSeq, triggerSeq := g.cfg.reorderPair[0], g.cfg.reorderPair[1]
		if seq == holdSeq {
			select {
			case <-g.reorderReady:
			case <-time.After(5 * time.Second):
			}
			_ = g.send(frame)
			return
		}
		if seq == triggerSeq {
			_ = g.send(frame)
			close(g.reorderReady)
			return
		}
	}
	_ = g.send(frame)
	if g.cfg.duplicateReply == seq {
		_ = g.send(frame)
	}
}

type maliciousRelayProxy struct {
	clientStream io.ReadWriteCloser
	guestStream  io.ReadWriteCloser

	clientPeer net.Conn
	guestMu    sync.Mutex
	clientMu   sync.Mutex

	capMu       sync.Mutex
	capturedC2G [][]byte
	capturedG2C [][]byte

	onC2G func(frame []byte, isRaw bool) ([][]byte, bool)
	onG2C func(frame []byte) ([][]byte, bool)

	doneC2G chan struct{}
	doneG2C chan struct{}
}

func startMaliciousRelayProxy(
	guestStream io.ReadWriteCloser,
	onC2G func(frame []byte, isRaw bool) ([][]byte, bool),
	onG2C func(frame []byte) ([][]byte, bool),
) *maliciousRelayProxy {
	clientEnd, proxyEnd := net.Pipe()
	p := &maliciousRelayProxy{
		clientStream: clientEnd,
		guestStream:  guestStream,
		clientPeer:   proxyEnd,
		onC2G:        onC2G,
		onG2C:        onG2C,
		doneC2G:      make(chan struct{}),
		doneG2C:      make(chan struct{}),
	}
	go p.pumpC2G()
	go p.pumpG2C()
	return p
}

func (p *maliciousRelayProxy) pumpC2G() {
	defer close(p.doneC2G)
	defer p.guestStream.Close()
	expectRaw := false
	for {
		maxB := MaxControlFrameBytes
		if expectRaw {
			maxB = MaxObjectBytes
		}
		frame, err := readFrame(p.clientPeer, maxB)
		if err != nil {
			return
		}
		isRaw := expectRaw
		if expectRaw {
			expectRaw = false
		} else if obj, err := parseStrictJSONObject(frame); err == nil {
			if op, err := obj.reqString("op"); err == nil && op == "open" {
				expectRaw = true
			}
		}

		p.capMu.Lock()
		p.capturedC2G = append(p.capturedC2G, append([]byte(nil), frame...))
		p.capMu.Unlock()

		out := [][]byte{frame}
		if p.onC2G != nil {
			var keep bool
			out, keep = p.onC2G(frame, isRaw)
			if !keep {
				return
			}
		}
		for _, f := range out {
			p.guestMu.Lock()
			err := writeFrame(p.guestStream, f)
			p.guestMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (p *maliciousRelayProxy) pumpG2C() {
	defer close(p.doneG2C)
	defer p.clientPeer.Close()
	for {
		frame, err := readFrame(p.guestStream, MaxReplyFrameBytes)
		if err != nil {
			return
		}
		p.capMu.Lock()
		p.capturedG2C = append(p.capturedG2C, append([]byte(nil), frame...))
		p.capMu.Unlock()

		out := [][]byte{frame}
		if p.onG2C != nil {
			var keep bool
			out, keep = p.onG2C(frame)
			if !keep {
				return
			}
		}
		for _, f := range out {
			p.clientMu.Lock()
			err := writeFrame(p.clientPeer, f)
			p.clientMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (p *maliciousRelayProxy) injectToGuest(payload []byte) error {
	p.guestMu.Lock()
	defer p.guestMu.Unlock()
	return writeFrame(p.guestStream, payload)
}

func (p *maliciousRelayProxy) dropClientSide() {
	_ = p.clientPeer.Close()
}

func (p *maliciousRelayProxy) close() {
	_ = p.clientStream.Close()
	_ = p.clientPeer.Close()
	_ = p.guestStream.Close()
	<-p.doneC2G
	<-p.doneG2C
}

func (p *maliciousRelayProxy) snapshotCaptured() (c2g, g2c [][]byte) {
	p.capMu.Lock()
	defer p.capMu.Unlock()
	c2g = append([][]byte(nil), p.capturedC2G...)
	g2c = append([][]byte(nil), p.capturedG2C...)
	return c2g, g2c
}

func noopAuthorize(context.Context) error { return nil }
