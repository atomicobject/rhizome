package policy

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

func (s *Server) authorizeVault(ctx context.Context, subject, vaultID, revision string) (vaultcatalog.Vault, error) {
	v, err := s.cfg.Catalog.Get(ctx, subject, vaultID)
	if err != nil {
		return vaultcatalog.Vault{}, err
	}
	if err := s.cfg.Access.CheckAccess(ctx, subject, v, revision); err != nil {
		return vaultcatalog.Vault{}, hosted.ErrDenied
	}
	return v, nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, session cloudauth.Session, vaultID string) {
	ctx := r.Context()
	// Check catalog membership and latest published revision access before waking a VM.
	preRev := ""
	if rev, revErr := s.cfg.Assignments.GetRevision(ctx, vaultID); revErr == nil {
		preRev = rev.Revision
	} else if !errors.Is(revErr, store.ErrNotFound) {
		fail(w, revErr)
		return
	}
	if _, err := s.authorizeVault(ctx, session.Subject, vaultID, preRev); err != nil {
		fail(w, err)
		return
	}
	// Ask the router to ensure a live claim for the latest published revision
	// (handling cold starts, router restarts, and newer published revisions),
	// but NEVER trust or sign the router's returned assignment directly.
	if s.cfg.Ensurer != nil {
		if _, err := s.cfg.Ensurer.EnsureVault(ctx, vaultID); err != nil {
			fail(w, err)
			return
		}
	}
	// Always reread the issuer-owned assignment directly from strongly consistent storage.
	assign, err := s.cfg.Assignments.GetAssignment(ctx, vaultID)
	if err != nil {
		fail(w, err)
		return
	}
	if rev, revErr := s.cfg.Assignments.GetRevision(ctx, vaultID); revErr == nil {
		if assign.Revision != rev.Revision || assign.Generation != rev.Generation {
			fail(w, hosted.ErrStale)
			return
		}
	} else if !errors.Is(revErr, store.ErrNotFound) {
		fail(w, revErr)
		return
	}
	if assign.Vault != vaultID || assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrDenied)
		return
	}
	// S4: Authorize the exact assignment revision being signed into the release manifest.
	if _, err := s.authorizeVault(ctx, session.Subject, vaultID, assign.Revision); err != nil {
		fail(w, err)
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
	assign, err := s.cfg.Assignments.GetAssignment(ctx, vaultID)
	if err != nil {
		fail(w, err)
		return
	}
	if assign.Vault != vaultID || assign.Generation != req.Generation || assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrStale)
		return
	}
	// S4/S46: Authorize the exact assignment revision and retain catalog epoch.
	authorizedVault, err := s.authorizeVault(ctx, session.Subject, vaultID, assign.Revision)
	if err != nil {
		fail(w, err)
		return
	}

	now := s.now()
	nowMS := now.UnixMilli()
	exp := now.Add(s.cfg.PermitTTL)
	expMS := exp.UnixMilli()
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
	var (
		hasIssued bool
		pending   issuedPermit
	)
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
		hasIssued = true
		pending = issuedPermit{
			subject:       session.Subject,
			vault:         assign.Vault,
			revision:      assign.Revision,
			lease:         assign.Lease,
			generation:    assign.Generation,
			e2eSessionID:  req.E2ESessionID,
			seq:           req.Seq,
			requestDigest: digest,
			requestNonce:  nonce,
			expiresAt:     exp,
		}
	}

	// S46: Cross the persistence barrier BEFORE acquiring gateMu, then atomically
	// recheck quarantine, live session, catalog membership, and catalog epoch
	// before issuing either permit type (handshake or request).
	if s.cfg.BeforeGate != nil {
		if err := s.cfg.BeforeGate(); err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
	}
	s.gateMu.Lock()
	if s.cfg.IsQuarantined != nil && s.cfg.IsQuarantined() {
		s.gateMu.Unlock()
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	live, liveErr := s.cfg.Accounts.Session(r)
	if liveErr != nil || live != session || !now.Before(live.Expires) {
		s.gateMu.Unlock()
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	select {
	case <-session.Done:
		s.gateMu.Unlock()
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	default:
	}
	curVault, curErr := s.cfg.Catalog.Get(ctx, session.Subject, vaultID)
	if curErr != nil || curVault.Epoch != authorizedVault.Epoch {
		s.gateMu.Unlock()
		if curErr != nil {
			fail(w, curErr)
		} else {
			fail(w, hosted.ErrDenied)
		}
		return
	}
	if hasIssued {
		s.pruneIssuedLocked(now)
		s.issuedPermits[permitID] = pending
	}
	s.gateMu.Unlock()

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

	var digest [32]byte
	var nonce [16]byte
	copy(digest[:], digestRaw)
	copy(nonce[:], nonceRaw)

	// S42: Run persistence-barrier / quarantine check BEFORE acquiring gateMu
	// (strictly preserving rwMu -> gateMu lock ordering).
	if s.cfg.BeforeGate != nil {
		if err := s.cfg.BeforeGate(); err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
	}

	// Atomic DeliveryGate critical section: coordinate session check, issued
	// single-use permit verification & consumption, fresh catalog/GitHub
	// authorization, strongly consistent assignment check, and P-256 unwrap.
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	if s.cfg.IsQuarantined != nil && s.cfg.IsQuarantined() {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}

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

	s.pruneIssuedLocked(now)
	issued, ok := s.issuedPermits[req.PermitID]
	if !ok || now.After(issued.expiresAt) {
		fail(w, hosted.ErrDenied)
		return
	}
	if issued.subject != session.Subject ||
		issued.vault != vaultID ||
		issued.generation != req.Generation ||
		issued.e2eSessionID != req.E2ESessionID ||
		issued.seq != req.Seq ||
		subtle.ConstantTimeCompare(issued.requestDigest[:], digest[:]) != 1 ||
		subtle.ConstantTimeCompare(issued.requestNonce[:], nonce[:]) != 1 {
		fail(w, hosted.ErrDenied)
		return
	}
	// Consume single-use permit atomically before verifying upstream/unwrapping.
	delete(s.issuedPermits, req.PermitID)

	assign, err := s.cfg.Assignments.GetAssignment(ctx, vaultID)
	if err != nil {
		fail(w, err)
		return
	}
	if assign.Vault != vaultID ||
		assign.Revision != issued.revision ||
		assign.Lease != issued.lease ||
		assign.Generation != issued.generation ||
		assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrStale)
		return
	}
	// S4: Authorize the EXACT active assignment revision (assign.Revision == issued.revision)
	// being unwrapped, NEVER an independently fetched latest published revision.
	if _, err := s.authorizeVault(ctx, session.Subject, vaultID, assign.Revision); err != nil {
		fail(w, err)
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
	wire.WriteJSON(w, http.StatusOK, map[string]string{
		"wrappedKey": base64.StdEncoding.EncodeToString(unwrapped),
	})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request, session cloudauth.Session, vaultID string) {
	if !s.chatEnabled() {
		fail(w, hosted.ErrDenied)
		return
	}
	var req struct {
		Generation uint64 `json:"generation"`
		Handle     string `json:"handle"`
		Question   string `json:"question"`
	}
	if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil ||
		req.Generation == 0 ||
		strings.TrimSpace(req.Handle) == "" ||
		strings.TrimSpace(req.Question) == "" ||
		len(req.Question) > 4096 {
		fail(w, wire.ErrInvalid)
		return
	}
	assign, err := s.cfg.Assignments.GetAssignment(r.Context(), vaultID)
	if err != nil {
		fail(w, err)
		return
	}
	if assign.Vault != vaultID || assign.Generation != req.Generation || assign.BundleDigest != s.cfg.BundleDigest {
		fail(w, hosted.ErrStale)
		return
	}
	v, err := s.authorizeVault(r.Context(), session.Subject, vaultID, assign.Revision)
	if err != nil {
		fail(w, err)
		return
	}
	if !v.Chat {
		fail(w, hosted.ErrDenied)
		return
	}
	var answer string
	if s.cfg.Chat != nil {
		answer, err = s.cfg.Chat.Ask(r.Context(), session, v, assign, req.Handle, req.Question)
	} else {
		answer, err = s.askModelBroker(r, session, v, assign, req.Handle, req.Question)
	}
	if err != nil {
		fail(w, err)
		return
	}
	wire.WriteJSON(w, http.StatusOK, map[string]any{
		"generation": assign.Generation,
		"answer":     answer,
	})
}

func (s *Server) revokeSubjectVaultLocked(subject, vaultID string) {
	for id, p := range s.issuedPermits {
		if p.subject == subject && (vaultID == "" || p.vault == vaultID) {
			delete(s.issuedPermits, id)
		}
	}
}

func (s *Server) pruneIssuedLocked(now time.Time) {
	for id, p := range s.issuedPermits {
		if now.After(p.expiresAt) {
			delete(s.issuedPermits, id)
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
