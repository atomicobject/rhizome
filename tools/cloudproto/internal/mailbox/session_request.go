package mailbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (s *Session) Request(
	ctx context.Context,
	exchange ExchangeFunc,
	subject, operation, value string,
	authorize hosted.Authorize,
) (hosted.Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if exchange == nil || authorize == nil {
		return hosted.Reply{}, fmt.Errorf("%w: exchange and authorize are required", ErrInvalidInput)
	}
	if err := confidential.ValidateToken(subject); err != nil {
		return hosted.Reply{}, fmt.Errorf("%w: invalid subject", ErrInvalidInput)
	}
	if err := confidential.ValidateOperationValue(operation, value); err != nil {
		return hosted.Reply{}, fmt.Errorf("%w: invalid operation or value", ErrInvalidInput)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != sessionReady || !s.hasRecipientHash {
		return hosted.Reply{}, fmt.Errorf("%w: session is not ready", ErrState)
	}

	if err := authorize(ctx); err != nil {
		return hosted.Reply{}, err
	}
	if !s.hasChallenge {
		next, err := s.refreshChallengeLocked(ctx, exchange)
		if err != nil {
			return hosted.Reply{}, err
		}
		s.guestChallenge = next
		s.hasChallenge = true
		if err := authorize(ctx); err != nil {
			return hosted.Reply{}, err
		}
	}

	nowMS := s.clock().UnixMilli()
	ttlMS := s.grantTTL.Milliseconds()
	if nowMS <= 0 || ttlMS <= 0 || ttlMS > confidential.MaxGrantTTL.Milliseconds() {
		return hosted.Reply{}, fmt.Errorf("%w: invalid grant deadline window", ErrGrantExpired)
	}
	issuedAtMS := nowMS
	expiresAtMS := nowMS + ttlMS

	s.seq++
	seq := s.seq
	guestChallenge := s.guestChallenge
	s.hasChallenge = false

	var reqNonce [16]byte
	if _, err := rand.Read(reqNonce[:]); err != nil {
		return hosted.Reply{}, fmt.Errorf("mailbox: generate request nonce: %w", err)
	}
	var aeadNonce [12]byte
	if _, err := rand.Read(aeadNonce[:]); err != nil {
		return hosted.Reply{}, fmt.Errorf("mailbox: generate aead nonce: %w", err)
	}
	reqDigest := confidential.RequestDigest(operation, value)
	grantTranscript := confidential.GrantTranscript(confidential.GrantParams{
		SessionBinding:   s.binding,
		RecipientKeyHash: s.recipientKeyHash,
		Subject:          subject,
		Operation:        operation,
		Seq:              seq,
		RequestDigest:    reqDigest,
		GuestChallenge:   guestChallenge,
		RequestNonce:     reqNonce,
		IssuedAtMS:       issuedAtMS,
		ExpiresAtMS:      expiresAtMS,
	})
	grantSig := ed25519.Sign(s.signingKey, grantTranscript)

	innerPlain, err := marshalCompactJSON(innerReqPlain{
		Grant: wireGrant{
			Run:              s.binding.Run,
			Vault:            s.binding.Vault,
			Revision:         s.binding.Revision,
			Lease:            s.binding.Lease,
			Generation:       s.binding.Generation,
			SessionID:        s.binding.SessionID,
			RecipientKeyHash: hex.EncodeToString(s.recipientKeyHash[:]),
			Subject:          subject,
			Operation:        operation,
			Seq:              seq,
			RequestDigest:    hex.EncodeToString(reqDigest[:]),
			GuestChallenge:   base64.StdEncoding.EncodeToString(guestChallenge[:]),
			RequestNonce:     base64.StdEncoding.EncodeToString(reqNonce[:]),
			IssuedAtMS:       issuedAtMS,
			ExpiresAtMS:      expiresAtMS,
			Signature:        base64.StdEncoding.EncodeToString(grantSig),
		},
		Value: value,
	})
	if err != nil {
		return hosted.Reply{}, fmt.Errorf("%w: encode encrypted request failed", ErrProtocol)
	}
	defer confidential.ZeroBytes(innerPlain)

	sealedReq, err := confidential.SealAESGCM(s.keys.C2GKey, aeadNonce, innerPlain, confidential.RequestAAD(s.binding, seq))
	if err != nil {
		return hosted.Reply{}, fmt.Errorf("%w: encrypt request failed", ErrProtocol)
	}

	resp, err := exchangeJSON(ctx, exchange, confidential.OpRequest, encryptedReq{
		V:          ProtocolVersion,
		Op:         confidential.OpRequest,
		Lease:      s.binding.Lease,
		SessionID:  s.binding.SessionID,
		Seq:        seq,
		Nonce:      base64.StdEncoding.EncodeToString(aeadNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealedReq),
	})
	if err != nil {
		return hosted.Reply{}, err
	}
	respLease, okL := decodeFieldString(resp, "lease")
	respSID, okS := decodeFieldString(resp, "session_id")
	respSeq, okSeq := decodeFieldExactUint64(resp, "seq")
	if !okL || !okS || !okSeq || respLease != s.binding.Lease || respSID != s.binding.SessionID || respSeq != seq {
		return hosted.Reply{}, fmt.Errorf("%w: reply sequence or session metadata mismatch", ErrStaleReply)
	}
	respNonceSlice, err := decodeExactB64Field(resp, "nonce", 12)
	if err != nil {
		return hosted.Reply{}, err
	}
	respCT, err := decodeStrictB64Field(resp, "ciphertext", MaxReplyCiphertextBytes)
	if err != nil {
		return hosted.Reply{}, err
	}
	var respNonce [12]byte
	copy(respNonce[:], respNonceSlice)
	replyPlain, err := confidential.OpenAESGCM(
		s.keys.G2CKey, respNonce, respCT, confidential.ResponseAAD(s.binding, seq, reqDigest, reqNonce),
	)
	if err != nil {
		return hosted.Reply{}, fmt.Errorf("%w: reply failed authentication", ErrStaleReply)
	}
	defer confidential.ZeroBytes(replyPlain)

	inner, err := decodeJSONObjectMap(replyPlain)
	if err != nil {
		return hosted.Reply{}, err
	}
	nextChalSlice, err := decodeExactB64Field(inner, "next_challenge", 32)
	if err != nil {
		return hosted.Reply{}, err
	}
	copy(s.guestChallenge[:], nextChalSlice)
	s.hasChallenge = true

	if s.clock().UnixMilli() > expiresAtMS {
		return hosted.Reply{}, fmt.Errorf("%w: reply received after grant deadline", ErrGrantExpired)
	}
	if err := authorize(ctx); err != nil {
		return hosted.Reply{}, err
	}

	innerOK, hasOK := decodeFieldBool(inner, "ok")
	if !hasOK {
		return hosted.Reply{}, fmt.Errorf("%w: missing boolean ok field in encrypted reply", ErrAuthentication)
	}
	if !innerOK {
		code, _ := decodeFieldString(inner, "code")
		return hosted.Reply{}, errorFromCode(code)
	}
	rev, okRev := decodeFieldString(inner, "revision")
	if !okRev || rev != s.binding.Revision {
		return hosted.Reply{}, fmt.Errorf("%w: reply revision does not match session revision", ErrStaleReply)
	}
	queryMS, hasQueryMS, err := decodeOptionalNonNegFloat64(inner, "query_ms")
	if err != nil {
		return hosted.Reply{}, err
	}
	if hasQueryMS {
		s.lastQueryMS = queryMS
	}

	if operation == confidential.ActionSearch {
		ids, err := decodeSearchIDs(inner)
		if err != nil {
			return hosted.Reply{}, err
		}
		return hosted.Reply{Handles: ids}, nil
	}
	body, err := decodeReadBody(inner)
	if err != nil {
		return hosted.Reply{}, err
	}
	return hosted.Reply{Body: body}, nil
}

func (s *Session) refreshChallengeLocked(ctx context.Context, exchange ExchangeFunc) ([32]byte, error) {
	s.ctrlSeq++
	ctrlSeq := s.ctrlSeq

	var clientNonce [16]byte
	if _, err := rand.Read(clientNonce[:]); err != nil {
		return [32]byte{}, fmt.Errorf("mailbox: generate client nonce: %w", err)
	}
	var aeadNonce [12]byte
	if _, err := rand.Read(aeadNonce[:]); err != nil {
		return [32]byte{}, fmt.Errorf("mailbox: generate aead nonce: %w", err)
	}
	reqPlain, err := marshalCompactJSON(nonceReqPlain{
		ClientNonce: base64.StdEncoding.EncodeToString(clientNonce[:]),
	})
	if err != nil {
		return [32]byte{}, fmt.Errorf("%w: encode nonce request failed", ErrProtocol)
	}
	sealed, err := confidential.SealAESGCM(s.keys.C2GKey, aeadNonce, reqPlain, confidential.NonceReqAAD(s.binding, ctrlSeq))
	if err != nil {
		return [32]byte{}, fmt.Errorf("%w: encrypt nonce request failed", ErrProtocol)
	}

	resp, err := exchangeJSON(ctx, exchange, confidential.OpNonce, nonceReq{
		V:          ProtocolVersion,
		Op:         confidential.OpNonce,
		Lease:      s.binding.Lease,
		SessionID:  s.binding.SessionID,
		CtrlSeq:    ctrlSeq,
		Nonce:      base64.StdEncoding.EncodeToString(aeadNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		return [32]byte{}, err
	}
	respLease, okL := decodeFieldString(resp, "lease")
	respSID, okS := decodeFieldString(resp, "session_id")
	respCtrl, okC := decodeFieldExactUint64(resp, "ctrl_seq")
	if !okL || !okS || !okC || respLease != s.binding.Lease || respSID != s.binding.SessionID || respCtrl != ctrlSeq {
		return [32]byte{}, fmt.Errorf("%w: nonce reply binding mismatch", ErrStaleReply)
	}
	respNonceSlice, err := decodeExactB64Field(resp, "nonce", 12)
	if err != nil {
		return [32]byte{}, err
	}
	respCT, err := decodeStrictB64Field(resp, "ciphertext", 4096)
	if err != nil {
		return [32]byte{}, err
	}
	var respNonce [12]byte
	copy(respNonce[:], respNonceSlice)
	plain, err := confidential.OpenAESGCM(
		s.keys.G2CKey, respNonce, respCT, confidential.NonceRespAAD(s.binding, ctrlSeq, clientNonce),
	)
	if err != nil {
		return [32]byte{}, fmt.Errorf("%w: nonce reply failed authentication", ErrStaleReply)
	}
	defer confidential.ZeroBytes(plain)

	inner, err := decodeJSONObjectMap(plain)
	if err != nil {
		return [32]byte{}, err
	}
	nextSlice, err := decodeExactB64Field(inner, "next_challenge", 32)
	if err != nil {
		return [32]byte{}, err
	}
	var next [32]byte
	copy(next[:], nextSlice)
	return next, nil
}
