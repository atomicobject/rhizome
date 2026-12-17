package readerclient

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	testEnvelopeLabel = "rhizome-cloudproto-test-envelope-v1"
	testPCR16Domain   = "rhizome-cloudproto-pcr16-vault-binding-v2"
)

type envelopeStage uint8

const (
	envelopeUnattested envelopeStage = iota
	envelopeAttested
	envelopeChallenged
	envelopeReleased
)

// ExpectedTestPCR16 computes the simulated SHA-384 PCR16 hex binding (run, vault)
// emitted by cmd/cloudguest/testrecipient --pooled for offline Docker tests only.
func ExpectedTestPCR16(run, vault string) (string, error) {
	if confidential.ValidateLabel(run) != nil || confidential.ValidateLabel(vault) != nil {
		return "", fmt.Errorf("%w: invalid run or vault label", ErrInvalidInput)
	}
	var zero [48]byte
	data := make([]byte, 0, len(testPCR16Domain)+len(run)+len(vault)+12)
	data = binary.BigEndian.AppendUint32(data, uint32(len(testPCR16Domain)))
	data = append(data, testPCR16Domain...)
	data = binary.BigEndian.AppendUint32(data, uint32(len(run)))
	data = append(data, run...)
	data = binary.BigEndian.AppendUint32(data, uint32(len(vault)))
	data = append(data, vault...)

	h := sha512.New384()
	_, _ = h.Write(zero[:])
	_, _ = h.Write(data)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// TestEnvelopes returns offline-Docker-only Attest and Wrap callbacks paired with
// cmd/cloudguest/testrecipient --pooled. The test recipient cannot attest hardware;
// never wire these callbacks into live Nitro Enclave attestation.
func TestEnvelopes(run, vault string, key [32]byte) (
	attest func(ctx context.Context, nonce, document, publicKey []byte) error,
	wrap func(ctx context.Context, document, challenge []byte) ([]byte, error),
) {
	wantPCR16, initErr := ExpectedTestPCR16(run, vault)
	vaultKey := key

	var (
		mu          sync.Mutex
		stage       envelopeStage
		attestedDoc []byte
		attestedPub *rsa.PublicKey
	)

	attest = func(ctx context.Context, nonce, document, publicKey []byte) error {
		if initErr != nil {
			return initErr
		}
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if len(nonce) != 32 {
			return authErr("attestation nonce must be 32 bytes")
		}
		if len(document) == 0 || len(document) > confidential.MaxDocumentBytes {
			return authErr("attestation document must be non-empty bytes")
		}
		if err := confidential.ValidateRSAPublicKeySPKI(publicKey); err != nil {
			return authErr("recipient public key must be RSA-2048 or larger")
		}
		parsedPub, err := x509.ParsePKIXPublicKey(publicKey)
		if err != nil {
			return authErr("recipient public key is not valid SPKI DER")
		}
		rsaPub, ok := parsedPub.(*rsa.PublicKey)
		if !ok {
			return authErr("recipient public key must be RSA")
		}

		obj, err := parseStrictJSONObject(document)
		if err != nil {
			return authErr("malformed synthetic attestation document")
		}
		testOnly, err := obj.reqBool("test_only")
		if err != nil || !testOnly {
			return authErr("expected synthetic pooled test_only document")
		}
		pooled, err := obj.reqBool("pooled")
		if err != nil || !pooled {
			return authErr("expected synthetic pooled test_only document")
		}
		docNonce, err := obj.reqBase64Exact("nonce", 32)
		if err != nil || subtle.ConstantTimeCompare(docNonce, nonce) != 1 {
			return authErr("attestation nonce mismatch")
		}
		docPub, err := obj.reqBase64("public_key", confidential.MaxPublicKeyBytes)
		if err != nil || subtle.ConstantTimeCompare(docPub, publicKey) != 1 {
			return authErr("attestation public_key mismatch")
		}
		docRun, err := obj.reqString("run")
		if err != nil || docRun != run {
			return authErr("attestation run/vault binding mismatch")
		}
		docVault, err := obj.reqString("vault")
		if err != nil || docVault != vault {
			return authErr("attestation run/vault binding mismatch")
		}
		locked, err := obj.reqBool("pcr16_locked")
		if err != nil || !locked {
			return authErr("attestation pcr16 is not locked")
		}
		gotPCR16, err := obj.reqString("pcr16")
		if err != nil || subtle.ConstantTimeCompare([]byte(gotPCR16), []byte(wantPCR16)) != 1 {
			return authErr("attestation pcr16 measurement mismatch")
		}

		mu.Lock()
		defer mu.Unlock()
		if stage != envelopeUnattested {
			return authErr("repeated attestation on callback pair")
		}
		attestedDoc = append([]byte(nil), document...)
		attestedPub = rsaPub
		stage = envelopeAttested
		return nil
	}

	wrap = func(ctx context.Context, document, challenge []byte) ([]byte, error) {
		if initErr != nil {
			return nil, initErr
		}
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}

		var payload [32]byte
		defer confidential.ZeroBytes(payload[:])

		mu.Lock()
		var pub *rsa.PublicKey
		if stage == envelopeUnattested || attestedPub == nil || len(attestedDoc) == 0 {
			mu.Unlock()
			return nil, fmt.Errorf("%w: unregistered recipient", hosted.ErrDenied)
		}
		if subtle.ConstantTimeCompare(document, attestedDoc) != 1 {
			mu.Unlock()
			return nil, fmt.Errorf("%w: wrap document does not match attested document", hosted.ErrDenied)
		}
		switch stage {
		case envelopeAttested:
			if len(challenge) != 32 {
				mu.Unlock()
				return nil, fmt.Errorf("%w: stage 1 wrap requires 32-byte challenge secret", hosted.ErrDenied)
			}
			copy(payload[:], challenge)
			pub = attestedPub
			stage = envelopeChallenged
		case envelopeChallenged:
			if challenge != nil {
				mu.Unlock()
				return nil, fmt.Errorf("%w: stage 2 wrap requires nil challenge for vault key release", hosted.ErrDenied)
			}
			payload = vaultKey
			pub = attestedPub
			stage = envelopeReleased
		default:
			mu.Unlock()
			return nil, fmt.Errorf("%w: envelope release already completed", hosted.ErrDenied)
		}
		mu.Unlock()

		env, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, payload[:], []byte(testEnvelopeLabel))
		if err != nil {
			return nil, fmt.Errorf("readerclient: test envelope encrypt failed: %w", err)
		}
		return env, nil
	}

	return attest, wrap
}
