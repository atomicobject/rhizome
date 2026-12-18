package router

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	wire.SetSecurityHeaders(w)
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
		return
	}
	if r.URL.Path == "/internal/router/ensure" && r.Method == http.MethodPost {
		if !wire.CheckInternalAuth(r, s.cfg.InternalAuthSecret) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		var req wire.EnsureVaultRequest
		if err := wire.DecodeStrictJSON(r.Body, 4096, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		assign, err := s.EnsureVault(r.Context(), req.Vault)
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.EnsureVaultResponse{Assignment: assign})
		return
	}
	if r.URL.Path == "/internal/router/sign-model-turn" && r.Method == http.MethodPost {
		if !wire.CheckInternalAuth(r, s.cfg.InternalAuthSecret) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		var req wire.SignModelTurnRequest
		if err := wire.DecodeStrictJSON(r.Body, 4096, &req); err != nil ||
			readerwire.ValidateLabel(req.Vault) != nil ||
			req.Generation == 0 ||
			readerwire.ValidateLabel(req.Lease) != nil ||
			strings.TrimSpace(req.Subject) == "" {
			fail(w, wire.ErrInvalid)
			return
		}
		digestRaw, err := readerwire.DecodeBase64Exact(req.Digest, 32)
		if err != nil {
			fail(w, wire.ErrInvalid)
			return
		}
		var digest [32]byte
		copy(digest[:], digestRaw)
		s.mu.Lock()
		vc := s.active[req.Vault]
		if vc == nil || vc.retired || !vc.client.Alive() || vc.assignment.Generation != req.Generation || vc.assignment.Lease != req.Lease {
			s.mu.Unlock()
			fail(w, hosted.ErrStale)
			return
		}
		vc.inFlight++
		vc.lastUsed = s.now()
		s.mu.Unlock()
		defer s.releaseClaim(vc)
		sig, err := vc.client.SignModelTurn(r.Context(), req.Subject, digest, func(context.Context) error { return nil })
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignModelTurnResponse{
			Signature: base64.StdEncoding.EncodeToString(sig),
		})
		return
	}

	if !s.edge.ValidateRequest(r) || !s.edge.ValidateSameOrigin(r) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	p := strings.TrimPrefix(r.URL.Path, "/api/vaults/")
	parts := strings.Split(p, "/")
	if len(parts) != 3 || parts[1] != "e2e" || readerwire.ValidateLabel(parts[0]) != nil {
		http.NotFound(w, r)
		return
	}
	vaultID, action := parts[0], parts[2]
	switch action {
	case "handshake":
		s.handleHandshake(w, r, vaultID)
	case "request":
		s.handleRelay(w, r, vaultID)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleHandshake(w http.ResponseWriter, r *http.Request, vaultID string) {
	var req struct {
		OuterPermit    wire.OuterPermit `json:"outerPermit"`
		E2ESessionID   string           `json:"e2eSessionId"`
		BrowserNonce   string           `json:"browserNonce"`
		BrowserECDHPub string           `json:"browserEcdhPub"`
	}
	if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil {
		fail(w, wire.ErrInvalid)
		return
	}
	if req.OuterPermit.Op != wire.OuterOpHandshake || req.OuterPermit.Vault != vaultID || req.OuterPermit.E2ESessionID != req.E2ESessionID {
		fail(w, hosted.ErrDenied)
		return
	}
	vc, release, err := s.admit(vaultID, req.OuterPermit, int64(len(req.BrowserNonce)+len(req.BrowserECDHPub)))
	if err != nil {
		fail(w, err)
		return
	}
	defer release()

	hsResp, err := vc.client.E2EHandshake(r.Context(), readerclient.E2EHandshakeRequest{
		E2ESessionID:   req.E2ESessionID,
		BrowserNonce:   req.BrowserNonce,
		BrowserECDHPub: req.BrowserECDHPub,
	}, func(context.Context) error { return nil })
	if err != nil {
		fail(w, err)
		return
	}
	wire.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"lease":          hsResp.Lease,
		"session_id":     hsResp.SessionID,
		"e2e_session_id": hsResp.E2ESessionID,
		"vm_nonce":       hsResp.VMNonce,
		"vm_ecdh_pub":    hsResp.VMECDHPub,
		"vm_sign_pub":    hsResp.VMSignPub,
		"bundle_digest":  hsResp.BundleDigest,
		"signature":      hsResp.Signature,
	})
}

func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request, vaultID string) {
	var req struct {
		OuterPermit  wire.OuterPermit `json:"outerPermit"`
		E2ESessionID string           `json:"e2eSessionId"`
		Seq          uint64           `json:"seq"`
		Ciphertext   string           `json:"ciphertext"`
	}
	maxBody := int64(s.limits.MaxCiphertextBytes)*2 + (16 << 10)
	if err := wire.DecodeStrictJSON(r.Body, maxBody, &req); err != nil {
		fail(w, wire.ErrInvalid)
		return
	}
	if req.OuterPermit.Op != wire.OuterOpRequest || req.OuterPermit.Vault != vaultID ||
		req.OuterPermit.E2ESessionID != req.E2ESessionID || req.OuterPermit.Seq != req.Seq || req.Seq == 0 {
		fail(w, hosted.ErrDenied)
		return
	}
	rawCT, err := base64.StdEncoding.DecodeString(req.Ciphertext)
	if err != nil || len(rawCT) == 0 || len(rawCT) > s.limits.MaxCiphertextBytes {
		fail(w, wire.ErrInvalid)
		return
	}

	vc, release, err := s.admit(vaultID, req.OuterPermit, int64(len(rawCT)))
	if err != nil {
		fail(w, err)
		return
	}
	defer release()

	s.recordFrame("request", vaultID, req.Ciphertext)

	relayResp, err := vc.client.E2ERelay(r.Context(), readerclient.E2ERelayRequest{
		E2ESessionID: req.E2ESessionID,
		Seq:          req.Seq,
		Ciphertext:   req.Ciphertext,
	}, func(context.Context) error { return nil })
	if err != nil {
		fail(w, err)
		return
	}

	// Charge reply ciphertext bytes against per-vault throughput budget.
	s.chargeReplyBytes(vaultID, int64(len(relayResp.Ciphertext)))
	s.recordFrame("response", vaultID, relayResp.Ciphertext)

	wire.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"lease":          relayResp.Lease,
		"session_id":     relayResp.SessionID,
		"e2e_session_id": relayResp.E2ESessionID,
		"seq":            relayResp.Seq,
		"ciphertext":     relayResp.Ciphertext,
		"wrapped_key":    relayResp.WrappedKey,
	})
}

func (s *Server) admit(vaultID string, permit wire.OuterPermit, reqBytes int64) (*vaultClaim, func(), error) {
	now := s.now()
	if err := wire.VerifyOuterPermit(s.cfg.PolicyPub, permit, now); err != nil {
		return nil, nil, hosted.ErrDenied
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for id, exp := range s.usedPermits {
		if now.After(exp) {
			delete(s.usedPermits, id)
		}
	}
	if _, used := s.usedPermits[permit.PermitID]; used {
		return nil, nil, hosted.ErrDenied
	}

	vc := s.active[vaultID]
	if vc == nil || vc.retired || !vc.client.Alive() ||
		vc.assignment.Lease != permit.Lease ||
		vc.assignment.Revision != permit.Revision ||
		vc.assignment.Generation != permit.Generation {
		return nil, nil, hosted.ErrStale
	}

	tr := s.traffic[vaultID]
	if tr == nil {
		tr = &vaultTraffic{}
		s.traffic[vaultID] = tr
	}
	cutoff := now.Add(-s.limits.RateWindow)
	kept := tr.samples[:0]
	var reqCount int
	var byteCount int64
	for _, sample := range tr.samples {
		if !sample.at.Before(cutoff) {
			kept = append(kept, sample)
			if sample.isRequest {
				reqCount++
			}
			byteCount += sample.bytes
		}
	}
	tr.samples = kept
	if tr.inFlight >= s.limits.MaxConcurrentPerParticle ||
		reqCount >= s.limits.MaxRequestsPerWindowPerParticle ||
		byteCount+reqBytes > s.limits.MaxBytesPerSecPerParticle {
		return nil, nil, hosted.ErrCapacity
	}

	s.usedPermits[permit.PermitID] = time.UnixMilli(permit.ExpiresAtMS).Add(time.Minute)
	tr.inFlight++
	tr.samples = append(tr.samples, windowSample{at: now, bytes: reqBytes, isRequest: true})
	vc.inFlight++
	vc.lastUsed = now

	released := false
	release := func() {
		var toRelease hosted.Claim
		s.mu.Lock()
		if !released {
			released = true
			if t := s.traffic[vaultID]; t != nil && t.inFlight > 0 {
				t.inFlight--
			}
			if vc.inFlight > 0 {
				vc.inFlight--
			}
			vc.lastUsed = s.now()
			if vc.inFlight == 0 && vc.retired && !vc.released && vc.claim != nil {
				vc.released = true
				toRelease = vc.claim
			}
		}
		s.mu.Unlock()
		if toRelease != nil {
			_ = toRelease.Release()
		}
	}
	return vc, release, nil
}

func (s *Server) chargeReplyBytes(vaultID string, n int64) {
	if n <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if tr := s.traffic[vaultID]; tr != nil {
		tr.samples = append(tr.samples, windowSample{at: s.now(), bytes: n, isRequest: false})
	}
}

func (s *Server) recordFrame(dir, vault, ct string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.observe {
		s.observed = append(s.observed, ObservedFrame{Direction: dir, Vault: vault, Ciphertext: ct})
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, wire.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, hosted.ErrDenied), errors.Is(err, wire.ErrDenied):
		code = http.StatusForbidden
	case errors.Is(err, store.ErrNotFound), errors.Is(err, hosted.ErrRemoved):
		code = http.StatusNotFound
	case errors.Is(err, hosted.ErrStale), errors.Is(err, hosted.ErrDisconnected):
		code = http.StatusConflict
	case errors.Is(err, hosted.ErrCapacity):
		code = http.StatusTooManyRequests
	}
	http.Error(w, http.StatusText(code), code)
}
