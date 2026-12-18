package policy

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

const maxBrokerNoteContextBytes = 64 << 10

func (s *Server) chatEnabled() bool {
	return s.cfg.Chat != nil || (s.cfg.Model != nil && s.cfg.ModelRouter != nil)
}

// askModelBroker fetches authoritative note evidence directly from the attested
// Nitro VM over an ephemeral P-256 E2E channel (keeping cloudrouter blind to
// plaintext), unwraps the response key inside the atomic DeliveryGate critical
// section (gateMu) with live session/assignment/access/consent/epoch checks,
// and invokes the Model Broker with VM-signed turn attestation.
func (s *Server) askModelBroker(
	r *http.Request,
	session cloudauth.Session,
	v vaultcatalog.Vault,
	assign wire.ActiveAssignment,
	handle, question string,
) (string, error) {
	ctx := r.Context()
	if s.cfg.Model == nil || s.cfg.ModelRouter == nil {
		return "", hosted.ErrDenied
	}
	if readerwire.ValidateOperationValue(readerwire.ActionRead, handle) != nil {
		return "", wire.ErrInvalid
	}
	modelPubRaw, err := base64.StdEncoding.DecodeString(assign.ModelPublicKey)
	if err != nil || len(modelPubRaw) != ed25519.PublicKeySize {
		return "", hosted.ErrDenied
	}
	modelPub := ed25519.PublicKey(modelPubRaw)

	// Recheck live session, assignment, GitHub access on assign.Revision,
	// chat consent, quarantine state, and catalog epoch (S37/S42).
	recheckLocked := func(checkCtx context.Context) error {
		if s.cfg.IsQuarantined != nil && s.cfg.IsQuarantined() {
			return hosted.ErrDisconnected
		}
		now := s.now()
		live, err := s.cfg.Accounts.Session(r)
		if err != nil || live != session || !now.Before(live.Expires) {
			return hosted.ErrDenied
		}
		select {
		case <-session.Done:
			return hosted.ErrDenied
		default:
		}
		curAssign, err := s.cfg.Assignments.GetAssignment(checkCtx, assign.Vault)
		if err != nil || curAssign.Vault != assign.Vault ||
			curAssign.Revision != assign.Revision ||
			curAssign.Lease != assign.Lease ||
			curAssign.Generation != assign.Generation ||
			curAssign.BundleDigest != s.cfg.BundleDigest {
			return hosted.ErrStale
		}
		curVault, err := s.authorizeVault(checkCtx, session.Subject, assign.Vault, assign.Revision)
		if err != nil || !curVault.Chat || curVault.Epoch != v.Epoch {
			return hosted.ErrDenied
		}
		return nil
	}
	recheck := func(checkCtx context.Context) error {
		if s.cfg.BeforeGate != nil {
			if err := s.cfg.BeforeGate(); err != nil {
				return err
			}
		}
		s.gateMu.Lock()
		defer s.gateMu.Unlock()
		return recheckLocked(checkCtx)
	}

	evidence, err := s.readAuthorizedNoteE2E(ctx, session.Subject, assign, handle, recheckLocked)
	if err != nil {
		return "", err
	}
	if len(evidence) > maxBrokerNoteContextBytes {
		evidence = evidence[:maxBrokerNoteContextBytes]
		for len(evidence) > 0 && !utf8.Valid(evidence) {
			evidence = evidence[:len(evidence)-1]
		}
	}
	if strings.TrimSpace(string(evidence)) == "" {
		return "", hosted.ErrRemoved
	}

	turn := modelcall.Turn{
		Subject:    session.Subject,
		Session:    session.ID,
		Vault:      assign.Vault,
		Revision:   assign.Revision,
		Lease:      assign.Lease,
		Question:   question,
		Context:    string(evidence),
		RepoID:     v.Binding.RepoID,
		Generation: int64(assign.Generation),
		Epoch:      v.Epoch,
		GuestKey:   modelPub,
	}
	signGuest := func(signCtx context.Context, digest [32]byte) ([]byte, error) {
		if err := recheck(signCtx); err != nil {
			return nil, err
		}
		return s.cfg.ModelRouter.SignModelTurn(signCtx, wire.SignModelTurnRequest{
			Vault:      assign.Vault,
			Generation: assign.Generation,
			Lease:      assign.Lease,
			Subject:    session.Subject,
			Digest:     base64.StdEncoding.EncodeToString(digest[:]),
		})
	}
	return s.cfg.Model.Ask(ctx, turn, signGuest, recheck)
}

func (s *Server) readAuthorizedNoteE2E(
	ctx context.Context,
	subject string,
	assign wire.ActiveAssignment,
	handle string,
	recheckLocked func(context.Context) error,
) ([]byte, error) {
	ephECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	var clientNonce [32]byte
	if _, err := rand.Read(clientNonce[:]); err != nil {
		return nil, err
	}
	e2eSessID := "chat-" + randomHex(12)
	now := s.now()
	nowMS := now.UnixMilli()
	expMS := now.Add(s.cfg.PermitTTL).UnixMilli()

	hsPermit, err := wire.SignOuterPermit(s.cfg.PolicyPriv, wire.OuterPermit{
		PermitID:     randomHex(16),
		Vault:        assign.Vault,
		Revision:     assign.Revision,
		Lease:        assign.Lease,
		Generation:   assign.Generation,
		E2ESessionID: e2eSessID,
		Op:           wire.OuterOpHandshake,
		Seq:          0,
		IssuedAtMS:   nowMS,
		ExpiresAtMS:  expMS,
	})
	if err != nil {
		return nil, err
	}

	var hsResp struct {
		OK           bool   `json:"ok"`
		Lease        string `json:"lease"`
		SessionID    string `json:"session_id"`
		E2ESessionID string `json:"e2e_session_id"`
		VMNonce      string `json:"vm_nonce"`
		VMECDHPub    string `json:"vm_ecdh_pub"`
		VMSignPub    string `json:"vm_sign_pub"`
		BundleDigest string `json:"bundle_digest"`
		Signature    string `json:"signature"`
	}
	if err := s.cfg.ModelRouter.E2EPost(ctx, "/api/vaults/"+assign.Vault+"/e2e/handshake", map[string]any{
		"outerPermit":    hsPermit,
		"e2eSessionId":   e2eSessID,
		"browserNonce":   base64.StdEncoding.EncodeToString(clientNonce[:]),
		"browserEcdhPub": base64.StdEncoding.EncodeToString(ephECDH.PublicKey().Bytes()),
	}, &hsResp); err != nil {
		return nil, err
	}
	if !hsResp.OK || hsResp.VMSignPub != assign.VMSignPub || hsResp.BundleDigest != s.cfg.BundleDigest {
		return nil, hosted.ErrDenied
	}
	vmNonceRaw, err := readerwire.DecodeBase64Exact(hsResp.VMNonce, 32)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	vmECDHRaw, err := readerwire.DecodeBase64Exact(hsResp.VMECDHPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	vmSignRaw, err := readerwire.DecodeBase64Exact(hsResp.VMSignPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	hsSigRaw, err := readerwire.DecodeBase64Exact(hsResp.Signature, readerwire.E2EP256SignatureSize)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	var vmNonce [32]byte
	copy(vmNonce[:], vmNonceRaw)
	hsTranscript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
		Vault:          assign.Vault,
		Revision:       assign.Revision,
		Lease:          assign.Lease,
		Generation:     assign.Generation,
		BundleDigest:   assign.BundleDigest,
		E2ESessionID:   e2eSessID,
		BrowserNonce:   clientNonce,
		VMNonce:        vmNonce,
		BrowserECDHPub: ephECDH.PublicKey().Bytes(),
		VMECDHPub:      vmECDHRaw,
		VMSignPub:      vmSignRaw,
	})
	vmSignPub, err := readerwire.ParseP256PublicKeyRaw(vmSignRaw)
	if err != nil || !readerwire.VerifyP256Raw(vmSignPub, hsTranscript, hsSigRaw) {
		return nil, hosted.ErrDenied
	}
	vmECDHPub, err := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHRaw)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	shared, err := ephECDH.ECDH(vmECDHPub)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	keys, err := readerwire.DeriveE2ESessionKeys(shared, hsTranscript)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	defer keys.Zero()

	const seq uint64 = 1
	var reqNonce [readerwire.E2ERequestNonceSize]byte
	if _, err := rand.Read(reqNonce[:]); err != nil {
		return nil, err
	}
	reqDigest := readerwire.E2ERequestDigest(readerwire.ActionRead, handle, reqNonce)
	outerReq, err := wire.SignOuterPermit(s.cfg.PolicyPriv, wire.OuterPermit{
		PermitID:     randomHex(16),
		Vault:        assign.Vault,
		Revision:     assign.Revision,
		Lease:        assign.Lease,
		Generation:   assign.Generation,
		E2ESessionID: e2eSessID,
		Op:           wire.OuterOpRequest,
		Seq:          seq,
		IssuedAtMS:   nowMS,
		ExpiresAtMS:  expMS,
	})
	if err != nil {
		return nil, err
	}
	innerPermit := readerwire.SignE2EPermit(s.cfg.PolicyPriv, readerwire.E2EPermitParams{
		Vault:         assign.Vault,
		Revision:      assign.Revision,
		Lease:         assign.Lease,
		Generation:    assign.Generation,
		Viewer:        subject,
		E2ESessionID:  e2eSessID,
		Operation:     readerwire.ActionRead,
		RequestDigest: reqDigest,
		Seq:           seq,
		RequestNonce:  reqNonce,
		IssuedAtMS:    nowMS,
		ExpiresAtMS:   expMS,
	})
	innerPayload, err := json.Marshal(map[string]any{
		"permit":        innerPermit,
		"value":         handle,
		"seal_response": true,
	})
	if err != nil {
		return nil, err
	}
	reqAAD := readerwire.E2ERequestAAD(assign.Vault, assign.Revision, assign.Lease, assign.Generation, e2eSessID, assign.BundleDigest, seq)
	sealedReq, err := readerwire.SealAESGCM(keys.B2GKey, readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, seq), innerPayload, reqAAD)
	if err != nil {
		return nil, err
	}

	var relayResp struct {
		OK           bool   `json:"ok"`
		Lease        string `json:"lease"`
		SessionID    string `json:"session_id"`
		E2ESessionID string `json:"e2e_session_id"`
		Seq          uint64 `json:"seq"`
		Ciphertext   string `json:"ciphertext"`
		WrappedKey   string `json:"wrapped_key"`
	}
	if err := s.cfg.ModelRouter.E2EPost(ctx, "/api/vaults/"+assign.Vault+"/e2e/request", map[string]any{
		"outerPermit":  outerReq,
		"e2eSessionId": e2eSessID,
		"seq":          seq,
		"ciphertext":   base64.StdEncoding.EncodeToString(sealedReq),
	}, &relayResp); err != nil {
		return nil, err
	}
	rawCT, err := base64.StdEncoding.DecodeString(relayResp.Ciphertext)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	rawGateWK, err := base64.StdEncoding.DecodeString(relayResp.WrappedKey)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	respAAD := readerwire.E2EResponseAAD(assign.Vault, assign.Revision, assign.Lease, assign.Generation, e2eSessID, assign.BundleDigest, seq, reqDigest, reqNonce)
	keyAAD := readerwire.E2EResponseKeyAAD(assign.Vault, assign.Revision, assign.Lease, assign.Generation, e2eSessID, assign.BundleDigest, seq, reqDigest, reqNonce)

	// S37/S42: Wait for any in-flight state persistence commit outside gateMu,
	// then enter the atomic DeliveryGate critical section (rechecking session,
	// assignment, GitHub access, chat consent, and catalog epoch immediately
	// BEFORE unwrapping the VM's sealed response key).
	if s.cfg.BeforeGate != nil {
		if err := s.cfg.BeforeGate(); err != nil {
			return nil, err
		}
	}
	s.gateMu.Lock()
	if err := recheckLocked(ctx); err != nil {
		s.gateMu.Unlock()
		return nil, err
	}
	browserWK, err := readerwire.OpenForDeliveryGate(s.cfg.GatePriv, keyAAD, rawGateWK)
	s.gateMu.Unlock()
	if err != nil {
		return nil, hosted.ErrDenied
	}

	plain, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, seq, respAAD, keyAAD, rawCT, browserWK)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	var readOut struct {
		OK   bool   `json:"ok"`
		Body string `json:"body"`
	}
	if err := json.Unmarshal(plain, &readOut); err != nil || !readOut.OK {
		return nil, hosted.ErrRemoved
	}
	return base64.StdEncoding.DecodeString(readOut.Body)
}
