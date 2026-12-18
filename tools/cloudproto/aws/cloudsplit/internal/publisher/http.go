package publisher

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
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
	if r.URL.Path == "/webhook" && s.cfg.WebhookHandler != nil {
		s.cfg.WebhookHandler.ServeHTTP(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/internal/issuer/") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !wire.CheckInternalAuth(r, s.cfg.InternalAuthSecret) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}

	ctx := r.Context()
	switch r.URL.Path {
	case "/internal/issuer/sign-assign":
		var req wire.SignAssignRequest
		if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		ch, err2 := decode32(req.AssignmentChallenge)
		nonce, err3 := decode32(req.AttestNonce)
		if err1 != nil || err2 != nil || err3 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		sig, err := s.signAssign(ctx, readerwire.AssignParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, AssignmentChallenge: ch, AttestNonce: nonce,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	case "/internal/issuer/attest":
		var req wire.AttestRequest
		if err := wire.DecodeStrictJSON(r.Body, 256<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		doc, err1 := base64.StdEncoding.DecodeString(req.Document)
		pub, err2 := base64.StdEncoding.DecodeString(req.PublicKey)
		modelPub, err3 := base64.StdEncoding.DecodeString(req.ModelPublicKey)
		e2ePub, err4 := base64.StdEncoding.DecodeString(req.E2EPublicKey)
		attestSig, err5 := base64.StdEncoding.DecodeString(req.E2EAttestSignature)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		if err := s.verifyAndAttest(ctx, readerclient.RemoteAttestParams{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			Document:           doc,
			PublicKey:          pub,
			ModelPublicKey:     ed25519.PublicKey(modelPub),
			E2EPublicKey:       e2ePub,
			BundleDigest:       req.BundleDigest,
			E2EAttestSignature: attestSig,
		}); err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "/internal/issuer/wrap":
		var req wire.WrapRequest
		if err := wire.DecodeStrictJSON(r.Body, 256<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		doc, err := base64.StdEncoding.DecodeString(req.Document)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		var secret []byte
		if req.Secret != "" {
			secret, err = base64.StdEncoding.DecodeString(req.Secret)
			if err != nil {
				http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
				return
			}
		}
		env, err := s.cfg.Envelopes.Wrap(ctx, req.Vault, req.Revision, doc, secret)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.WrapResponse{Envelope: base64.StdEncoding.EncodeToString(env)})

	case "/internal/issuer/sign-challenge":
		var req wire.SignChallengeRequest
		if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		ch, err2 := decode32(req.AssignmentChallenge)
		nonce, err3 := decode32(req.AttestNonce)
		envHash, err4 := decode32(req.ChallengeEnvelopeHash)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		sig, err := s.signChallenge(ctx, readerwire.ChallengeParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, AssignmentChallenge: ch, AttestNonce: nonce, ChallengeEnvelopeHash: envHash,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	case "/internal/issuer/sign-open":
		var req wire.SignOpenRequest
		if err := wire.DecodeStrictJSON(r.Body, 32<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		ch, err2 := decode32(req.AssignmentChallenge)
		cHash, err3 := decode32(req.ChallengeEnvelopeHash)
		vHash, err4 := decode32(req.VaultKeyEnvelopeHash)
		ctHash, err5 := decode32(req.CiphertextHash)
		hsNonce, err6 := decode32(req.HandshakeNonce)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || err6 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		sig, err := s.signOpen(ctx, readerwire.OpenParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, AssignmentChallenge: ch,
			ChallengeEnvelopeHash: cHash, VaultKeyEnvelopeHash: vHash,
			CiphertextHash: ctHash, CiphertextLen: req.CiphertextLen, HandshakeNonce: hsNonce,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	case "/internal/issuer/sign-model-turn":
		var req wire.SignModelTurnGrantRequest
		if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		reqDigest, err2 := decode32(req.RequestDigest)
		sessNonce, err3 := decode32(req.SessionNonce)
		reqNonceRaw, err4 := readerwire.DecodeBase64Exact(req.RequestNonce, 16)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		var reqNonce [16]byte
		copy(reqNonce[:], reqNonceRaw)
		sig, err := s.signModelTurnGrant(ctx, readerwire.GrantParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, Subject: req.Subject, Operation: req.Operation,
			Seq: req.Seq, RequestDigest: reqDigest, SessionNonce: sessNonce,
			RequestNonce: reqNonce, IssuedAtMS: req.IssuedAtMS, ExpiresAtMS: req.ExpiresAtMS,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	default:
		http.NotFound(w, r)
	}
}

func decode32(b64 string) ([32]byte, error) {
	var out [32]byte
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != 32 {
		return out, wire.ErrInvalid
	}
	copy(out[:], raw)
	return out, nil
}
