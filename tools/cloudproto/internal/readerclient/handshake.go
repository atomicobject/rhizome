package readerclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func (c *Client) startHandshake(
	ctx context.Context,
	assign hosted.Assignment,
	check hosted.Authorize,
	stopWatch func() bool,
) error {
	defer stopWatch()

	if err := check(ctx); err != nil {
		return err
	}

	var rawSessionID [32]byte
	if _, err := rand.Read(rawSessionID[:]); err != nil {
		return fmt.Errorf("%w: generate session id: %v", ErrProtocol, err)
	}
	sessionID := hex.EncodeToString(rawSessionID[:])

	var issuerNonce [32]byte
	if _, err := rand.Read(issuerNonce[:]); err != nil {
		return fmt.Errorf("%w: generate attest nonce: %v", ErrProtocol, err)
	}

	binding := readerwire.SessionBinding{
		Run:        assign.Run,
		Vault:      assign.Vault,
		Revision:   assign.Revision,
		Lease:      assign.Lease,
		Generation: uint64(assign.Generation),
		SessionID:  sessionID,
	}
	assignParams := readerwire.AssignParamsV2{
		SessionBinding:      binding,
		RecipientKeyHash:    c.fingerprint,
		AssignmentChallenge: c.challenge,
		AttestNonce:         issuerNonce,
	}
	assignTranscript := readerwire.AssignTranscriptV2(assignParams)
	var assignSig []byte
	if c.remoteSigner != nil {
		var err error
		assignSig, err = c.remoteSigner.SignAssign(ctx, assignParams)
		if err != nil {
			return err
		}
		if len(assignSig) != ed25519.SignatureSize {
			return authErr("remote issuer returned invalid assign signature")
		}
	} else {
		var err error
		assignSig, err = c.signTranscript(assignTranscript)
		if err != nil {
			return err
		}
	}

	if err := c.writeJSONLocked(ctx, map[string]any{
		"v":            readerwire.PooledProtocolVersion,
		"op":           readerwire.OpAssign,
		"run":          assign.Run,
		"vault":        assign.Vault,
		"revision":     assign.Revision,
		"lease":        assign.Lease,
		"generation":   uint64(assign.Generation),
		"session_id":   sessionID,
		"fingerprint":  c.fingerprintHex,
		"challenge":    c.challengeHex,
		"attest_nonce": base64.StdEncoding.EncodeToString(issuerNonce[:]),
		"signature":    base64.StdEncoding.EncodeToString(assignSig),
	}); err != nil {
		return c.preferContextErr(ctx, err)
	}

	assignResp, err := readJSONObject(c.stream, MaxControlFrameBytes)
	if err != nil {
		return c.preferContextErr(ctx, err)
	}
	if err := checkOuterV2(assignResp, readerwire.OpAssign); err != nil {
		return err
	}
	document, err := assignResp.reqBase64("document", readerwire.MaxDocumentBytes)
	if err != nil {
		return err
	}
	publicKey, err := assignResp.reqBase64("public_key", readerwire.MaxPublicKeyBytes)
	if err != nil {
		return err
	}
	if err := readerwire.ValidateRSAPublicKeySPKI(publicKey); err != nil {
		return authErr("recipient public key must be RSA-2048 or larger")
	}
	gotFP := sha256.Sum256(publicKey)
	if subtle.ConstantTimeCompare(gotFP[:], c.fingerprint[:]) != 1 {
		return authErr("attested public key does not match boot hello fingerprint")
	}

	modelKey, err := assignResp.reqBase64Exact("model_public_key", ed25519.PublicKeySize)
	if err != nil {
		return err
	}
	var (
		e2ePubKey    []byte
		bundleDigest string
		e2eAttestSig []byte
	)
	if _, hasE2E := assignResp["e2e_public_key"]; hasE2E {
		e2ePubKey, err = assignResp.reqBase64Exact("e2e_public_key", readerwire.E2EP256PublicKeySize)
		if err != nil {
			return err
		}
		if _, err := readerwire.ParseP256PublicKeyRaw(e2ePubKey); err != nil {
			return authErr("invalid e2e public key in assign response")
		}
		bundleDigest, err = assignResp.reqString("bundle_digest")
		if err != nil || readerwire.ValidateToken(bundleDigest) != nil {
			return authErr("invalid bundle_digest in assign response")
		}
		e2eAttestSig, err = assignResp.reqBase64Exact("e2e_attest_signature", ed25519.SignatureSize)
		if err != nil {
			return authErr("missing or invalid e2e_attest_signature in assign response")
		}
		commit := readerwire.E2EAttestCommitment(assignTranscript, e2ePubKey, bundleDigest)
		if !ed25519.Verify(modelKey, commit[:], e2eAttestSig) {
			return authErr("e2e identity commitment failed verification")
		}
	}
	attestNonce := readerwire.ModelAttestNonceV2(assignTranscript, modelKey)
	if c.remoteSigner != nil {
		if err := c.remoteSigner.VerifyAndAttest(ctx, RemoteAttestParams{
			SessionBinding:     binding,
			Document:           document,
			PublicKey:          publicKey,
			ModelPublicKey:     append(ed25519.PublicKey(nil), modelKey...),
			E2EPublicKey:       append([]byte(nil), e2ePubKey...),
			BundleDigest:       bundleDigest,
			E2EAttestSignature: append([]byte(nil), e2eAttestSig...),
		}); err != nil {
			return err
		}
	} else if err := assign.Attest(ctx, attestNonce[:], document, publicKey); err != nil {
		return err
	}
	if err := check(ctx); err != nil {
		return err
	}

	var sessionSecret [32]byte
	defer readerwire.ZeroBytes(sessionSecret[:])
	if _, err := rand.Read(sessionSecret[:]); err != nil {
		return fmt.Errorf("%w: generate session secret: %v", ErrProtocol, err)
	}
	challengeEnv, err := assign.Wrap(ctx, document, sessionSecret[:])
	if err != nil {
		return err
	}
	if len(challengeEnv) == 0 || len(challengeEnv) > readerwire.MaxEnvelopeBytes {
		return protocolErr("wrap(document, secret) returned invalid envelope")
	}
	if err := check(ctx); err != nil {
		return err
	}

	challengeEnvHash := sha256.Sum256(challengeEnv)
	challengeParams := readerwire.ChallengeParamsV2{
		SessionBinding:        binding,
		RecipientKeyHash:      c.fingerprint,
		AssignmentChallenge:   c.challenge,
		AttestNonce:           attestNonce,
		ChallengeEnvelopeHash: challengeEnvHash,
	}
	challengeTranscript := readerwire.ChallengeTranscriptV2(challengeParams)
	challengeTransHash := sha256.Sum256(challengeTranscript)
	var challengeSig []byte
	if c.remoteSigner != nil {
		challengeSig, err = c.remoteSigner.SignChallenge(ctx, challengeParams)
		if err != nil {
			return err
		}
		if len(challengeSig) != ed25519.SignatureSize {
			return authErr("remote issuer returned invalid challenge signature")
		}
	} else {
		challengeSig, err = c.signTranscript(challengeTranscript)
		if err != nil {
			return err
		}
	}

	keys, err := readerwire.DerivePooledSessionKeys(sessionSecret, challengeTransHash)
	if err != nil {
		return fmt.Errorf("%w: derive session keys: %v", ErrProtocol, err)
	}
	committed := false
	defer func() {
		if !committed {
			keys.Zero()
		}
	}()

	if err := c.writeJSONLocked(ctx, map[string]any{
		"v":          readerwire.PooledProtocolVersion,
		"op":         readerwire.OpChallenge,
		"lease":      assign.Lease,
		"session_id": sessionID,
		"envelope":   base64.StdEncoding.EncodeToString(challengeEnv),
		"signature":  base64.StdEncoding.EncodeToString(challengeSig),
	}); err != nil {
		return c.preferContextErr(ctx, err)
	}

	chalResp, err := readJSONObject(c.stream, MaxControlFrameBytes)
	if err != nil {
		return c.preferContextErr(ctx, err)
	}
	if err := checkOuterV2(chalResp, readerwire.OpChallenge); err != nil {
		return err
	}
	gotProof, err := chalResp.reqBase64Exact("proof", 32)
	if err != nil {
		return err
	}
	hsSlice, err := chalResp.reqBase64Exact("guest_challenge", 32)
	if err != nil {
		return err
	}
	var handshakeNonce [32]byte
	copy(handshakeNonce[:], hsSlice)
	wantProof := readerwire.ComputeProofV2(keys.ProofKey, challengeTransHash, handshakeNonce)
	if subtle.ConstantTimeCompare(gotProof, wantProof[:]) != 1 {
		return authErr("guest failed challenge proof of possession")
	}

	if err := check(ctx); err != nil {
		return err
	}

	vaultEnv, err := assign.Wrap(ctx, document, nil)
	if err != nil {
		return err
	}
	if len(vaultEnv) == 0 || len(vaultEnv) > readerwire.MaxEnvelopeBytes {
		return protocolErr("wrap(document, nil) returned invalid envelope")
	}
	if err := check(ctx); err != nil {
		return err
	}

	return c.finishOpen(ctx, binding, modelKey, e2ePubKey, bundleDigest, keys, challengeEnvHash, vaultEnv, handshakeNonce, assign.Ciphertext, check, stopWatch, &committed)
}

func (c *Client) finishOpen(
	ctx context.Context,
	binding readerwire.SessionBinding,
	modelKey ed25519.PublicKey,
	e2ePubKey []byte,
	bundleDigest string,
	keys readerwire.PooledSessionKeys,
	challengeEnvHash [32]byte,
	vaultEnv []byte,
	handshakeNonce [32]byte,
	ciphertext []byte,
	check hosted.Authorize,
	stopWatch func() bool,
	committed *bool,
) error {
	vaultEnvHash := sha256.Sum256(vaultEnv)
	ctHash := sha256.Sum256(ciphertext)
	ctLen := uint64(len(ciphertext))

	openParams := readerwire.OpenParamsV2{
		SessionBinding:        binding,
		RecipientKeyHash:      c.fingerprint,
		AssignmentChallenge:   c.challenge,
		ChallengeEnvelopeHash: challengeEnvHash,
		VaultKeyEnvelopeHash:  vaultEnvHash,
		CiphertextHash:        ctHash,
		CiphertextLen:         ctLen,
		HandshakeNonce:        handshakeNonce,
	}
	openTranscript := readerwire.OpenTranscriptV2(openParams)
	var openSig []byte
	if c.remoteSigner != nil {
		var err error
		openSig, err = c.remoteSigner.SignOpen(ctx, openParams, AttestedIdentity{
			ModelPublicKey: append(ed25519.PublicKey(nil), modelKey...),
			E2EPublicKey:   append([]byte(nil), e2ePubKey...),
			BundleDigest:   bundleDigest,
		})
		if err != nil {
			return err
		}
		if len(openSig) != ed25519.SignatureSize {
			return authErr("remote issuer returned invalid open signature")
		}
	} else {
		var err error
		openSig, err = c.signTranscript(openTranscript)
		if err != nil {
			return err
		}
	}

	var beforeStats ObjectWriterStats
	if c.stager != nil {
		beforeStats = c.stager.Stats()
		if _, err := c.stager.Publish(ciphertext); err != nil {
			return err
		}
	}

	openHeader := map[string]any{
		"v":                 readerwire.PooledProtocolVersion,
		"op":                readerwire.OpOpen,
		"lease":             binding.Lease,
		"session_id":        binding.SessionID,
		"envelope":          base64.StdEncoding.EncodeToString(vaultEnv),
		"ciphertext_len":    ctLen,
		"ciphertext_sha256": hex.EncodeToString(ctHash[:]),
		"signature":         base64.StdEncoding.EncodeToString(openSig),
	}

	// Write open header and raw ciphertext concurrently with reading the open
	// reply so a large ciphertext cannot deadlock if the guest rejects open early.
	writeErrCh := make(chan error, 1)
	go func() {
		if err := c.acquireWrite(ctx); err != nil {
			writeErrCh <- err
			return
		}
		defer c.releaseWrite()
		if err := writeJSONFrame(c.stream, openHeader); err != nil {
			writeErrCh <- err
			return
		}
		writeErrCh <- writeFrame(c.stream, ciphertext)
	}()

	openResp, readErr := readJSONObject(c.stream, MaxControlFrameBytes)
	if readErr != nil {
		_ = c.closeStream()
		<-writeErrCh
		return c.preferContextErr(ctx, readErr)
	}
	if err := checkOuterV2(openResp, readerwire.OpOpen); err != nil {
		_ = c.closeStream()
		<-writeErrCh
		return err
	}
	if writeErr := <-writeErrCh; writeErr != nil {
		return c.preferContextErr(ctx, writeErr)
	}

	var objectBytes int64
	if c.stager != nil {
		afterStats := c.stager.Stats()
		if afterStats.SubstitutedFrames-beforeStats.SubstitutedFrames != 1 ||
			afterStats.SubstitutedBytes-beforeStats.SubstitutedBytes != int64(len(ciphertext)) {
			return protocolErr("snapshot did not use the object channel")
		}
		objectBytes = int64(len(ciphertext))
	}

	doneVal, err := openResp.reqBool("done")
	if err != nil || !doneVal {
		return staleReplyErr("guest did not finalize open")
	}

	ackCT, err := openResp.reqBase64("ciphertext", MaxAckCiphertext)
	if err != nil {
		return err
	}
	ackNonce := readerwire.DeriveDirectionalNonceV2(keys.G2CIV, dirG2CReply, 0)
	ackAAD := readerwire.OpenAckAADV2(binding, ctHash, handshakeNonce)
	ackPlain, err := readerwire.OpenAESGCM(keys.G2CKey, ackNonce, ackCT, ackAAD)
	if err != nil {
		return staleReplyErr("open acknowledgment failed authentication")
	}
	defer readerwire.ZeroBytes(ackPlain)

	ack, err := parseStrictJSONObject(ackPlain)
	if err != nil {
		return authErr("malformed open acknowledgment payload")
	}
	snSlice, err := ack.reqBase64Exact("session_nonce", 32)
	if err != nil {
		return err
	}
	var sessionNonce [32]byte
	copy(sessionNonce[:], snSlice)

	rss, hasRSS, err := ack.optPosInt64("peak_rss_kib")
	if err != nil {
		return err
	}
	openMS, hasOpenMS, err := ack.optNonNegFloat("open_ms")
	if err != nil {
		return err
	}

	if err := check(ctx); err != nil {
		return err
	}
	// Stop Open's context watcher before committing ready so the session outlives Open's ctx.
	if stopWatch() {
		return ctx.Err()
	}

	c.mu.Lock()
	if c.closing || c.state != stateStarting {
		c.mu.Unlock()
		return disconnectedErr(stateErr("session closed during open"))
	}
	c.binding = binding
	c.modelKey = modelKey
	c.e2ePubKey = e2ePubKey
	c.bundleDigest = bundleDigest
	c.keys = keys
	readerwire.ZeroBytes(c.keys.ProofKey[:])
	c.sessionNonce = sessionNonce
	if hasRSS {
		c.metrics.PeakRSSKiB = rss
	}
	if hasOpenMS {
		c.metrics.Open = time.Duration(math.Round(openMS * float64(time.Millisecond)))
	}
	c.metrics.ObjectBytes = objectBytes
	c.state = stateReady
	readerDone := make(chan struct{})
	c.readerDone = readerDone
	*committed = true
	c.mu.Unlock()

	go c.readerLoop(readerDone)
	return nil
}
