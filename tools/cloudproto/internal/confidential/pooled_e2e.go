package confidential

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

type e2eSession struct {
	id     string
	keys   readerwire.E2ESessionKeys
	replay replayWindow
}

type pooledE2EHandshakeRequest struct {
	Version        int    `json:"v"`
	Op             string `json:"op"`
	Lease          string `json:"lease"`
	SessionID      string `json:"session_id"`
	E2ESessionID   string `json:"e2e_session_id"`
	BrowserNonce   string `json:"browser_nonce"`
	BrowserECDHPub string `json:"browser_ecdh_pub"`
}

type pooledE2EHandshakeResponse struct {
	Version      int    `json:"v"`
	Op           string `json:"op"`
	OK           bool   `json:"ok"`
	Lease        string `json:"lease,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	E2ESessionID string `json:"e2e_session_id,omitempty"`
	VMNonce      string `json:"vm_nonce,omitempty"`
	VMECDHPub    string `json:"vm_ecdh_pub,omitempty"`
	VMSignPub    string `json:"vm_sign_pub,omitempty"`
	BundleDigest string `json:"bundle_digest,omitempty"`
	Signature    string `json:"signature,omitempty"`
	Code         string `json:"code,omitempty"`
}

type pooledE2ERequest struct {
	Version      int    `json:"v"`
	Op           string `json:"op"`
	Lease        string `json:"lease"`
	SessionID    string `json:"session_id"`
	E2ESessionID string `json:"e2e_session_id"`
	Seq          uint64 `json:"seq"`
	Ciphertext   string `json:"ciphertext"`
}

type pooledE2EInnerRequest struct {
	Permit       readerwire.E2EPermit `json:"permit"`
	Value        string               `json:"value"`
	SealResponse bool                 `json:"seal_response,omitempty"`
}

type pooledE2EResponse struct {
	Version      int    `json:"v"`
	Op           string `json:"op"`
	OK           bool   `json:"ok"`
	Lease        string `json:"lease,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	E2ESessionID string `json:"e2e_session_id,omitempty"`
	Seq          uint64 `json:"seq,omitempty"`
	Ciphertext   string `json:"ciphertext,omitempty"`
	WrappedKey   string `json:"wrapped_key,omitempty"`
	Code         string `json:"code,omitempty"`
}

func (g *PooledGuest) handleE2EHandshake(raw []byte, writer *pooledFrameWriter) error {
	var req pooledE2EHandshakeRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		_ = sendFatalError(writer, readerwire.OpE2EHandshake, 0, readerwire.CodeInvalidRequest)
		return readerwire.ErrMalformedFrame
	}

	g.mu.Lock()
	if g.state != pooledStateReady || g.e2eSigner == nil || len(g.e2ePubRaw) != readerwire.E2EP256PublicKeySize {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpE2EHandshake, 0, readerwire.CodeInvalidState)
		return readerwire.ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpE2EHandshake, 0, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	binding := g.binding
	if len(g.policySigner) == 0 {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeUnauthorized)
	}
	bundleDigest := g.bundleDigest
	e2eSigner := g.e2eSigner
	vmSignPub := append([]byte(nil), g.e2ePubRaw...)

	if readerwire.ValidateToken(req.E2ESessionID) != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInvalidRequest)
	}
	browserNonceSlice, err := readerwire.DecodeBase64Exact(req.BrowserNonce, readerwire.E2ENonceSize)
	if err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInvalidRequest)
	}
	browserECDHPubBytes, err := readerwire.DecodeBase64Exact(req.BrowserECDHPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInvalidRequest)
	}
	browserECDHPub, err := readerwire.ParseP256ECDHPublicKeyRaw(browserECDHPubBytes)
	if err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInvalidRequest)
	}
	if _, exists := g.e2eSessions[req.E2ESessionID]; exists {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeReplay)
	}

	vmECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInternal)
	}
	var vmNonce [readerwire.E2ENonceSize]byte
	if _, err := rand.Read(vmNonce[:]); err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInternal)
	}
	shared, err := vmECDH.ECDH(browserECDHPub)
	if err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInvalidRequest)
	}
	defer readerwire.ZeroBytes(shared)

	var browserNonce [readerwire.E2ENonceSize]byte
	copy(browserNonce[:], browserNonceSlice)
	vmECDHPubBytes := vmECDH.PublicKey().Bytes()

	transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
		Vault:          binding.Vault,
		Revision:       binding.Revision,
		Lease:          binding.Lease,
		Generation:     binding.Generation,
		BundleDigest:   bundleDigest,
		E2ESessionID:   req.E2ESessionID,
		BrowserNonce:   browserNonce,
		VMNonce:        vmNonce,
		BrowserECDHPub: browserECDHPubBytes,
		VMECDHPub:      vmECDHPubBytes,
		VMSignPub:      vmSignPub,
	})
	keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
	if err != nil {
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInternal)
	}
	sig, err := readerwire.SignP256Raw(e2eSigner, transcript)
	if err != nil {
		keys.Zero()
		g.mu.Unlock()
		return writeE2EHandshakeError(writer, binding, req.E2ESessionID, readerwire.CodeInternal)
	}

	for len(g.e2eSessions) >= readerwire.MaxE2ESessions && len(g.e2eSessionOrder) > 0 {
		oldID := g.e2eSessionOrder[0]
		copy(g.e2eSessionOrder, g.e2eSessionOrder[1:])
		g.e2eSessionOrder[len(g.e2eSessionOrder)-1] = ""
		g.e2eSessionOrder = g.e2eSessionOrder[:len(g.e2eSessionOrder)-1]
		if oldSess, ok := g.e2eSessions[oldID]; ok {
			oldSess.keys.Zero()
			delete(g.e2eSessions, oldID)
		}
	}

	g.e2eSessions[req.E2ESessionID] = &e2eSession{
		id:   req.E2ESessionID,
		keys: keys,
	}
	g.e2eSessionOrder = append(g.e2eSessionOrder, req.E2ESessionID)
	g.mu.Unlock()

	frame, err := json.Marshal(pooledE2EHandshakeResponse{
		Version:      readerwire.PooledProtocolVersion,
		Op:           readerwire.OpE2EHandshake,
		OK:           true,
		Lease:        binding.Lease,
		SessionID:    binding.SessionID,
		E2ESessionID: req.E2ESessionID,
		VMNonce:      base64.StdEncoding.EncodeToString(vmNonce[:]),
		VMECDHPub:    base64.StdEncoding.EncodeToString(vmECDHPubBytes),
		VMSignPub:    base64.StdEncoding.EncodeToString(vmSignPub),
		BundleDigest: bundleDigest,
		Signature:    base64.StdEncoding.EncodeToString(sig[:]),
	})
	if err != nil {
		return err
	}
	return writer.writeFrame(frame)
}

func writeE2EHandshakeError(writer *pooledFrameWriter, binding readerwire.SessionBinding, e2eSessionID, code string) error {
	frame, err := json.Marshal(pooledE2EHandshakeResponse{
		Version:      readerwire.PooledProtocolVersion,
		Op:           readerwire.OpE2EHandshake,
		OK:           false,
		Lease:        binding.Lease,
		SessionID:    binding.SessionID,
		E2ESessionID: e2eSessionID,
		Code:         code,
	})
	if err != nil {
		return err
	}
	return writer.writeFrame(frame)
}
