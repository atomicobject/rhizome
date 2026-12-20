package readerclient

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

type fakeRemoteIssuer struct {
	issuerPriv           ed25519.PrivateKey
	attest               func(ctx context.Context, nonce, doc, pub []byte) error
	lastAssignTranscript []byte
	assigns              int
	attests              int
	challenges           int
	opens                int
	lastID               AttestedIdentity
}

func (f *fakeRemoteIssuer) SignAssign(_ context.Context, p readerwire.AssignParamsV2) ([]byte, error) {
	f.assigns++
	tr := readerwire.AssignTranscriptV2(p)
	f.lastAssignTranscript = append([]byte(nil), tr...)
	return ed25519.Sign(f.issuerPriv, tr), nil
}

func (f *fakeRemoteIssuer) VerifyAndAttest(ctx context.Context, p RemoteAttestParams) error {
	f.attests++
	if len(p.E2EPublicKey) != readerwire.E2EP256PublicKeySize || len(p.E2EAttestSignature) != ed25519.SignatureSize {
		return ErrAuthentication
	}
	if f.attest != nil {
		nonce := readerwire.ModelAttestNonceV2(f.lastAssignTranscript, p.ModelPublicKey)
		return f.attest(ctx, nonce[:], p.Document, p.PublicKey)
	}
	return nil
}

func (f *fakeRemoteIssuer) SignChallenge(_ context.Context, p readerwire.ChallengeParamsV2) ([]byte, error) {
	f.challenges++
	return ed25519.Sign(f.issuerPriv, readerwire.ChallengeTranscriptV2(p)), nil
}

func (f *fakeRemoteIssuer) SignOpen(_ context.Context, p readerwire.OpenParamsV2, id AttestedIdentity) ([]byte, error) {
	f.opens++
	f.lastID = id
	return ed25519.Sign(f.issuerPriv, readerwire.OpenTranscriptV2(p)), nil
}

func TestNewWithRemoteIssuerBlocksLegacyAndSupportsE2E(t *testing.T) {
	t.Parallel()
	issuerPub, issuerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const bundleDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	cConn, gConn := net.Pipe()
	rec := newInProcessTestRecipient(t)
	guest, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:             issuerPub,
		Recipient:          rec,
		TmpDir:             t.TempDir(),
		VerifyScratch:      func(string) error { return nil },
		PolicySigner:       policyPub,
		DeliveryGatePubKey: gatePriv.PublicKey(),
		BundleDigest:       bundleDigest,
	})
	if err != nil {
		t.Fatal(err)
	}
	guestCtx, guestCancel := context.WithCancel(context.Background())
	guestDone := make(chan struct{})
	go func() {
		defer close(guestDone)
		_ = guest.ServeStdio(guestCtx, gConn, gConn)
	}()
	t.Cleanup(func() {
		guestCancel()
		_ = gConn.Close()
		<-guestDone
		_ = guest.Close()
	})

	remote := &fakeRemoteIssuer{issuerPriv: issuerPriv}
	if _, err := NewWithRemoteIssuer(context.Background(), cConn, nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nil remote signer: got %v, want ErrInvalidInput", err)
	}

	rawClient, err := NewWithRemoteIssuer(context.Background(), cConn, remote)
	if err != nil {
		t.Fatalf("NewWithRemoteIssuer: %v", err)
	}
	c := rawClient.(*Client)
	t.Cleanup(func() { _ = c.Close() })

	cli := buildTestCLI(t)
	vaultKey, ct, probes := buildTestSnapshot(t, cli, "alpha", "r1", 4)
	assign := makeAssignment("remote-run", "alpha", "r1", "lease-remote-1", 1, vaultKey, ct)
	remote.attest = assign.Attest
	if err := c.Open(context.Background(), assign, noopAuthorize); err != nil {
		t.Fatalf("Open via remote issuer: %v", err)
	}
	if remote.assigns != 1 || remote.challenges != 1 || remote.opens != 1 {
		t.Fatalf("expected 1/1/1 remote signatures, got %d/%d/%d", remote.assigns, remote.challenges, remote.opens)
	}
	if !bytes.Equal(remote.lastID.E2EPublicKey, c.E2EPublicKey()) ||
		!bytes.Equal(remote.lastID.ModelPublicKey, c.ModelPublicKey()) ||
		remote.lastID.BundleDigest != bundleDigest {
		t.Fatalf("remote SignOpen did not receive verified AttestedIdentity")
	}

	// Legacy plaintext OpRequest must fail closed when no local Issuer signer is held.
	if _, err := c.Request(context.Background(), "alice", readerwire.ActionSearch, probes[0].query, noopAuthorize); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("legacy Request without local signer: got %v, want ErrAuthentication", err)
	}

	// Full E2E handshake + sealed request/response succeeds with zero local Issuer key.
	browserECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var browserNonce [32]byte
	_, _ = rand.Read(browserNonce[:])
	const e2eSessID = "remote-browser-1"

	hsResp, err := c.E2EHandshake(context.Background(), E2EHandshakeRequest{
		E2ESessionID:   e2eSessID,
		BrowserNonce:   base64.StdEncoding.EncodeToString(browserNonce[:]),
		BrowserECDHPub: base64.StdEncoding.EncodeToString(browserECDH.PublicKey().Bytes()),
	}, noopAuthorize)
	if err != nil {
		t.Fatalf("E2EHandshake: %v", err)
	}
	vmECDHBytes, err := base64.StdEncoding.DecodeString(hsResp.VMECDHPub)
	if err != nil {
		t.Fatal(err)
	}
	vmECDHPub, err := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHBytes)
	if err != nil {
		t.Fatal(err)
	}
	vmNonceBytes, err := base64.StdEncoding.DecodeString(hsResp.VMNonce)
	if err != nil {
		t.Fatal(err)
	}
	vmSignBytes, err := base64.StdEncoding.DecodeString(hsResp.VMSignPub)
	if err != nil {
		t.Fatal(err)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(hsResp.Signature)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(vmSignBytes, c.E2EPublicKey()) {
		t.Fatal("handshake vm_sign_pub mismatch")
	}
	var vmNonce [32]byte
	copy(vmNonce[:], vmNonceBytes)
	shared, err := browserECDH.ECDH(vmECDHPub)
	if err != nil {
		t.Fatal(err)
	}
	binding := c.Binding()
	transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
		Vault:          binding.Vault,
		Revision:       binding.Revision,
		Lease:          binding.Lease,
		Generation:     binding.Generation,
		E2ESessionID:   e2eSessID,
		BundleDigest:   bundleDigest,
		BrowserNonce:   browserNonce,
		VMNonce:        vmNonce,
		BrowserECDHPub: browserECDH.PublicKey().Bytes(),
		VMECDHPub:      vmECDHBytes,
		VMSignPub:      vmSignBytes,
	})
	vmPubParsed, err := readerwire.ParseP256PublicKeyRaw(vmSignBytes)
	if err != nil || !readerwire.VerifyP256Raw(vmPubParsed, transcript, sigBytes) {
		t.Fatal("handshake signature invalid")
	}
	keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
	if err != nil {
		t.Fatal(err)
	}

	var reqNonce [16]byte
	_, _ = rand.Read(reqNonce[:])
	nowMS := time.Now().UnixMilli()
	digest := readerwire.E2ERequestDigest(readerwire.ActionSearch, probes[0].query, reqNonce)
	permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
		Vault:         binding.Vault,
		Revision:      binding.Revision,
		Lease:         binding.Lease,
		Generation:    binding.Generation,
		Viewer:        "alice",
		E2ESessionID:  e2eSessID,
		Operation:     readerwire.ActionSearch,
		Seq:           1,
		RequestDigest: digest,
		RequestNonce:  reqNonce,
		IssuedAtMS:    nowMS - 1000,
		ExpiresAtMS:   nowMS + 30_000,
	})
	inner, err := json.Marshal(map[string]any{
		"permit":        permit,
		"value":         probes[0].query,
		"seal_response": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sealedReq, err := readerwire.SealAESGCM(
		keys.B2GKey,
		readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, 1),
		inner,
		readerwire.E2ERequestAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, 1),
	)
	if err != nil {
		t.Fatal(err)
	}
	relayResp, err := c.E2ERelay(context.Background(), E2ERelayRequest{
		E2ESessionID: e2eSessID,
		Seq:          1,
		Ciphertext:   base64.StdEncoding.EncodeToString(sealedReq),
	}, noopAuthorize)
	if err != nil {
		t.Fatalf("E2ERelay: %v", err)
	}
	if relayResp.WrappedKey == "" || relayResp.Ciphertext == "" {
		t.Fatalf("expected sealed response ciphertext and wrapped_key, got %+v", relayResp)
	}
	rawGateWK, err := readerwire.DecodeBase64Strict(relayResp.WrappedKey, 1024)
	if err != nil {
		t.Fatal(err)
	}
	rawCT, err := readerwire.DecodeBase64Strict(relayResp.Ciphertext, MaxReplyFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	respAAD := readerwire.E2EResponseAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, 1, digest, reqNonce)
	keyAAD := readerwire.E2EResponseKeyAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, 1, digest, reqNonce)

	// Hostile relay bypass must fail before DeliveryGate unwrap.
	if _, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 1, respAAD, keyAAD, rawCT, rawGateWK); err == nil {
		t.Fatal("decrypted gate-wrapped response without DeliveryGate")
	}
	unwrappedWK, err := readerwire.OpenForDeliveryGate(gatePriv, keyAAD, rawGateWK)
	if err != nil {
		t.Fatalf("OpenForDeliveryGate: %v", err)
	}
	plain, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 1, respAAD, keyAAD, rawCT, unwrappedWK)
	if err != nil {
		t.Fatalf("OpenE2EResponse: %v", err)
	}
	if len(plain) == 0 {
		t.Fatal("empty decrypted E2E response")
	}
}
