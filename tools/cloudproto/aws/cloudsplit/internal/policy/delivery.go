package policy

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

func (s *Server) authorizeVault(ctx context.Context, subject, vaultID string) (vaultcatalog.Vault, error) {
	v, err := s.cfg.Catalog.Get(ctx, subject, vaultID)
	if err != nil {
		return vaultcatalog.Vault{}, err
	}
	if err := s.cfg.Access.CheckAccess(ctx, subject, v); err != nil {
		return vaultcatalog.Vault{}, hosted.ErrDenied
	}
	return v, nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, session cloudauth.Session, vaultID string) {
	ctx := r.Context()
	if _, err := s.authorizeVault(ctx, session.Subject, vaultID); err != nil {
		fail(w, err)
		return
	}
	assign, err := s.cfg.Assignments.GetAssignment(ctx, vaultID)
	if errors.Is(err, store.ErrNotFound) && s.cfg.Ensurer != nil {
		assign, err = s.cfg.Ensurer.EnsureVault(ctx, vaultID)
	}
	if err != nil {
		fail(w, err)
		return
	}
	if assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrDenied)
		return
	}
	nowMS := s.now().UnixMilli()
	manifest, err := readerwire.SignE2EReleaseManifest(s.cfg.ManifestPriv, readerwire.E2EReleaseManifest{
		Vault:        assign.Vault,
		Revision:     assign.Revision,
		Lease:        assign.Lease,
		Generation:   assign.Generation,
		BundleDigest: assign.BundleDigest,
		VMSignPub:    assign.VMSignPub,
		IssuedAtMS:   nowMS,
		ExpiresAtMS:  nowMS + s.cfg.ManifestTTL.Milliseconds(),
	})
	if err != nil {
		fail(w, err)
		return
	}
	wire.WriteJSON(w, http.StatusOK, map[string]any{
		"ready":      true,
		"generation": assign.Generation,
		"revision":   assign.Revision,
		"manifest":   manifest,
	})
}

func (s *Server) handlePermit(w http.ResponseWriter, r *http.Request, session cloudauth.Session, vaultID string) {
	ctx := r.Context()
	var req struct {
		Generation    uint64 `json:"generation"`
		E2ESessionID  string `json:"e2eSessionId"`
		Op            string `json:"op"`
		Seq           uint64 `json:"seq"`
		RequestDigest string `json:"requestDigest,omitempty"` // base64 32B (required for op != handshake)
		RequestNonce  string `json:"requestNonce,omitempty"`  // base64 16B (required for op != handshake)
	}
	if err := wire.DecodeStrictJSON(r.Body, 8<<10, &req); err != nil || req.Generation == 0 || readerwire.ValidateToken(req.E2ESessionID) != nil {
		fail(w, wire.ErrInvalid)
		return
	}
	if _, err := s.authorizeVault(ctx, session.Subject, vaultID); err != nil {
		fail(w, err)
		return
	}
	assign, err := s.cfg.Assignments.GetAssignment(ctx, vaultID)
	if err != nil {
		fail(w, err)
		return
	}
	if assign.Generation != req.Generation || assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrStale)
		return
	}

	now := s.now()
	nowMS := now.UnixMilli()
	expMS := now.Add(s.cfg.PermitTTL).UnixMilli()
	permitID := randomHex(16)

	outerOp := wire.OuterOpRequest
	if req.Op == wire.OuterOpHandshake {
		outerOp = wire.OuterOpHandshake
		if req.Seq != 0 {
			fail(w, wire.ErrInvalid)
			return
		}
	} else {
		if req.Seq == 0 || (req.Op != readerwire.ActionBrowse && req.Op != readerwire.ActionSearch && req.Op != readerwire.ActionRead) {
			fail(w, wire.ErrInvalid)
			return
		}
	}

	outer, err := wire.SignOuterPermit(s.cfg.PolicyPriv, wire.OuterPermit{
		PermitID:     permitID,
		Vault:        assign.Vault,
		Revision:     assign.Revision,
		Lease:        assign.Lease,
		Generation:   assign.Generation,
		E2ESessionID: req.E2ESessionID,
		Op:           outerOp,
		Seq:          req.Seq,
		IssuedAtMS:   nowMS,
		ExpiresAtMS:  expMS,
	})
	if err != nil {
		fail(w, err)
		return
	}

	resp := map[string]any{
		"outerPermit": outer,
	}
	if outerOp == wire.OuterOpRequest {
		digestRaw, err := readerwire.DecodeBase64Exact(req.RequestDigest, 32)
		if err != nil {
			fail(w, wire.ErrInvalid)
			return
		}
		nonceRaw, err := readerwire.DecodeBase64Exact(req.RequestNonce, 16)
		if err != nil {
			fail(w, wire.ErrInvalid)
			return
		}
		var digest [32]byte
		var nonce [16]byte
		copy(digest[:], digestRaw)
		copy(nonce[:], nonceRaw)
		inner := readerwire.SignE2EPermit(s.cfg.PolicyPriv, readerwire.E2EPermitParams{
			Vault:         assign.Vault,
			Revision:      assign.Revision,
			Lease:         assign.Lease,
			Generation:    assign.Generation,
			Viewer:        session.Subject,
			E2ESessionID:  req.E2ESessionID,
			Operation:     req.Op,
			RequestDigest: digest,
			Seq:           req.Seq,
			RequestNonce:  nonce,
			IssuedAtMS:    nowMS,
			ExpiresAtMS:   expMS,
		})
		resp["innerPermit"] = inner
	}

	// Re-verify live session before returning permit.
	if live, err := s.cfg.Accounts.Session(r); err != nil || live != session {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	wire.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeliver(w http.ResponseWriter, r *http.Request, session cloudauth.Session, vaultID string) {
	ctx := r.Context()
	var req struct {
		PermitID      string `json:"permitId"`
		Generation    uint64 `json:"generation"`
		E2ESessionID  string `json:"e2eSessionId"`
		Seq           uint64 `json:"seq"`
		RequestDigest string `json:"requestDigest"`
		RequestNonce  string `json:"requestNonce"`
		WrappedKey    string `json:"wrappedKey"`
	}
	if err := wire.DecodeStrictJSON(r.Body, 8<<10, &req); err != nil ||
		readerwire.ValidateToken(req.PermitID) != nil ||
		req.Generation == 0 || req.Seq == 0 ||
		readerwire.ValidateToken(req.E2ESessionID) != nil {
		fail(w, wire.ErrInvalid)
		return
	}
	digestRaw, err := readerwire.DecodeBase64Exact(req.RequestDigest, 32)
	if err != nil {
		fail(w, wire.ErrInvalid)
		return
	}
	nonceRaw, err := readerwire.DecodeBase64Exact(req.RequestNonce, 16)
	if err != nil {
		fail(w, wire.ErrInvalid)
		return
	}
	gateWK, err := readerwire.DecodeBase64Strict(req.WrappedKey, 1024)
	if err != nil {
		fail(w, wire.ErrInvalid)
		return
	}

	// Fresh upstream GitHub permission check before acquiring delivery lock.
	if _, err := s.authorizeVault(ctx, session.Subject, vaultID); err != nil {
		fail(w, err)
		return
	}
	assign, err := s.cfg.Assignments.GetAssignment(ctx, vaultID)
	if err != nil {
		fail(w, err)
		return
	}

	var digest [32]byte
	var nonce [16]byte
	copy(digest[:], digestRaw)
	copy(nonce[:], nonceRaw)

	// Atomic DeliveryGate critical section: serialize live session check,
	// single-use permit replay check, active assignment check, and P-256 unwrap.
	s.gateMu.Lock()
	defer s.gateMu.Unlock()

	now := s.now()
	live, err := s.cfg.Accounts.Session(r)
	if err != nil || live != session || !now.Before(live.Expires) {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	select {
	case <-session.Done:
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	default:
	}
	if assign.Generation != req.Generation || assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrStale)
		return
	}
	s.pruneConsumedLocked(now)
	if _, replayed := s.consumedPermits[req.PermitID]; replayed {
		fail(w, hosted.ErrDenied)
		return
	}

	keyAAD := readerwire.E2EResponseKeyAAD(
		assign.Vault,
		assign.Revision,
		assign.Lease,
		assign.Generation,
		req.E2ESessionID,
		assign.BundleDigest,
		req.Seq,
		digest,
		nonce,
	)
	unwrapped, err := readerwire.OpenForDeliveryGate(s.cfg.GatePriv, keyAAD, gateWK)
	if err != nil {
		fail(w, hosted.ErrDenied)
		return
	}
	s.consumedPermits[req.PermitID] = now.Add(2 * wire.MaxOuterPermitTTL)
	wire.WriteJSON(w, http.StatusOK, map[string]string{
		"wrappedKey": base64.StdEncoding.EncodeToString(unwrapped),
	})
}

func (s *Server) pruneConsumedLocked(now time.Time) {
	for id, exp := range s.consumedPermits {
		if now.After(exp) {
			delete(s.consumedPermits, id)
		}
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, wire.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, hosted.ErrDenied), errors.Is(err, wire.ErrDenied):
		code = http.StatusForbidden
	case errors.Is(err, hosted.ErrRemoved), errors.Is(err, store.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, hosted.ErrStale), errors.Is(err, hosted.ErrDisconnected):
		code = http.StatusConflict
	case errors.Is(err, hosted.ErrCapacity):
		code = http.StatusTooManyRequests
	}
	http.Error(w, http.StatusText(code), code)
}
