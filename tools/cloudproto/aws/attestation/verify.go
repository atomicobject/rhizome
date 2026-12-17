package attestation

import (
	"crypto/ecdsa"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"math"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/fxamacker/cbor/v2"
)

const (
	coseSign1Tag   = 18
	coseAlgHeader  = 1
	coseAlgES384   = -35
	es384CoordSize = 48
	es384SigSize   = 96
)

var (
	outerCBORMode cbor.DecMode
	innerCBORMode cbor.DecMode
)

func init() {
	var err error
	outerCBORMode, err = cbor.DecOptions{
		DupMapKey:       cbor.DupMapKeyEnforcedAPF,
		MaxNestedLevels: 16,
	}.DecMode()
	if err != nil {
		panic(err)
	}
	innerCBORMode, err = cbor.DecOptions{
		DupMapKey:       cbor.DupMapKeyEnforcedAPF,
		TagsMd:          cbor.TagsForbidden,
		MaxNestedLevels: 16,
	}.DecMode()
	if err != nil {
		panic(err)
	}
}

// Verify validates a Nitro COSE_Sign1 attestation document against the pinned root,
// time window, nonce, canonical RSA SPKI public key, and expected PCR measurements.
func Verify(nonce, document, publicKey []byte, measurements map[string]string, opts *VerifyOptions) error {
	if len(nonce) == 0 || len(nonce) > MaxNonceBytes {
		return newAttestationError("nonce must be 1..512 bytes")
	}
	if len(document) == 0 || len(document) > MaxDocumentBytes {
		return newAttestationError("document must be non-empty bytes within size limit")
	}
	if _, err := ValidateRSASPKIDER(publicKey); err != nil {
		return err
	}
	expectedMeasurements, err := ValidateMeasurements(measurements)
	if err != nil {
		return &AttestationError{Msg: err.Error(), Err: err}
	}

	checkTime, maxAge, maxFutureSkew, rootCert, err := resolveVerifyOptions(opts)
	if err != nil {
		return err
	}

	protectedBytes, payloadBytes, signature, err := parseCOSESign1(document)
	if err != nil {
		return err
	}
	payload, err := parsePayload(payloadBytes, nonce, publicKey, checkTime, maxAge, maxFutureSkew)
	if err != nil {
		return err
	}

	leafPub, err := verifyCertChain(payload.certificate, payload.cabundle, rootCert, checkTime, payload.docTime)
	if err != nil {
		return err
	}
	if err := verifyCOSESignature(leafPub, protectedBytes, payloadBytes, signature); err != nil {
		return err
	}
	return verifyPCRMeasurements(payload.pcrs, expectedMeasurements)
}

// VerifyPooled validates a pooled Nitro attestation document against PCR0 and canonical PCR16.
func VerifyPooled(
	nonce, document, publicKey []byte,
	run, vault, pcr0 string,
	extra map[string]string,
	opts *VerifyOptions,
) (map[string]string, error) {
	expected, err := PooledMeasurements(run, vault, pcr0, extra)
	if err != nil {
		return nil, &AttestationError{Msg: err.Error(), Err: err}
	}
	if err := Verify(nonce, document, publicKey, expected, opts); err != nil {
		return nil, err
	}
	return expected, nil
}

func resolveVerifyOptions(opts *VerifyOptions) (time.Time, time.Duration, time.Duration, *x509.Certificate, error) {
	checkTime := time.Now().UTC()
	maxAge := DefaultMaxAge
	maxFutureSkew := DefaultMaxFutureSkew
	var rootCert *x509.Certificate

	if opts != nil {
		if opts.MaxAge < 0 || opts.MaxFutureSkew < 0 {
			return time.Time{}, 0, 0, nil, newAttestationError("invalid attestation time bounds")
		}
		if opts.MaxAge > 0 {
			maxAge = opts.MaxAge
		}
		if opts.MaxFutureSkew > 0 {
			maxFutureSkew = opts.MaxFutureSkew
		}
		if !opts.Now.IsZero() {
			checkTime = opts.Now.UTC()
		}
		rootCert = opts.RootCert
	}
	if rootCert == nil {
		var err error
		rootCert, err = PinnedAWSRootCertificate()
		if err != nil {
			return time.Time{}, 0, 0, nil, err
		}
	}
	return checkTime, maxAge, maxFutureSkew, rootCert, nil
}

func decodeCBORExact(mode cbor.DecMode, raw []byte, label string) (any, error) {
	var val any
	rest, err := mode.UnmarshalFirst(raw, &val)
	if err != nil {
		return nil, newAttestationErrorf("invalid CBOR in %s: %v", label, err)
	}
	if len(rest) != 0 {
		return nil, newAttestationErrorf("trailing bytes after CBOR in %s", label)
	}
	return val, nil
}

func asStrictInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case int64:
		return n, true
	default:
		return 0, false
	}
}

func parseCOSESign1(document []byte) ([]byte, []byte, []byte, error) {
	var inner any
	var err error
	if document[0]>>5 == 6 {
		var rawTag cbor.RawTag
		rest, tagErr := outerCBORMode.UnmarshalFirst(document, &rawTag)
		if tagErr != nil {
			return nil, nil, nil, newAttestationErrorf("invalid CBOR in COSE_Sign1: %v", tagErr)
		}
		if len(rest) != 0 {
			return nil, nil, nil, newAttestationError("trailing bytes after CBOR in COSE_Sign1")
		}
		if rawTag.Number != coseSign1Tag {
			return nil, nil, nil, newAttestationErrorf("unexpected CBOR tag %d; expected COSE_Sign1 tag 18", rawTag.Number)
		}
		inner, err = decodeCBORExact(innerCBORMode, rawTag.Content, "COSE_Sign1")
	} else {
		inner, err = decodeCBORExact(innerCBORMode, document, "COSE_Sign1")
	}
	if err != nil {
		return nil, nil, nil, err
	}

	coseArray, ok := inner.([]any)
	if !ok || len(coseArray) != 4 {
		return nil, nil, nil, newAttestationError("COSE_Sign1 must be a 4-element array")
	}

	protectedBytes, ok := coseArray[0].([]byte)
	if !ok || len(protectedBytes) == 0 {
		return nil, nil, nil, newAttestationError("COSE_Sign1 protected header must be non-empty bytes")
	}
	protectedVal, err := decodeCBORExact(innerCBORMode, protectedBytes, "COSE protected header")
	if err != nil {
		return nil, nil, nil, err
	}
	protectedMap, ok := protectedVal.(map[any]any)
	if !ok || len(protectedMap) != 1 {
		return nil, nil, nil, newAttestationError("COSE protected header must contain only alg")
	}
	for k, v := range protectedMap {
		ki, keyOK := asStrictInt64(k)
		if !keyOK || ki != coseAlgHeader {
			return nil, nil, nil, newAttestationError("COSE protected header must contain only alg")
		}
		vi, valOK := asStrictInt64(v)
		if !valOK || vi != coseAlgES384 {
			return nil, nil, nil, newAttestationError("COSE algorithm must be ES384 (-35)")
		}
	}

	unprotected, ok := coseArray[1].(map[any]any)
	if !ok || len(unprotected) != 0 {
		return nil, nil, nil, newAttestationError("COSE_Sign1 unprotected header must be an empty map")
	}

	payloadBytes, ok := coseArray[2].([]byte)
	if !ok || len(payloadBytes) == 0 || len(payloadBytes) > MaxPayloadBytes {
		return nil, nil, nil, newAttestationError("COSE_Sign1 payload must be non-empty bytes within size limit")
	}
	signature, ok := coseArray[3].([]byte)
	if !ok || len(signature) != es384SigSize {
		return nil, nil, nil, newAttestationError("COSE_Sign1 ES384 signature must be 96 bytes")
	}
	return protectedBytes, payloadBytes, signature, nil
}

func verifyCOSESignature(leafPub *ecdsa.PublicKey, protectedBytes, payloadBytes, signature []byte) error {
	r := new(big.Int).SetBytes(signature[:es384CoordSize])
	s := new(big.Int).SetBytes(signature[es384CoordSize:])
	if r.Sign() <= 0 || s.Sign() <= 0 {
		return newAttestationError("COSE_Sign1 signature components must be non-zero")
	}
	// Non-nil empty slice encodes CBOR empty byte string (0x40), not null.
	sigStruct, err := cbor.Marshal([]any{"Signature1", protectedBytes, []byte{}, payloadBytes})
	if err != nil {
		return newAttestationErrorf("marshal COSE Sig_structure: %v", err)
	}
	digest := sha512.Sum384(sigStruct)
	if !ecdsa.Verify(leafPub, digest[:], r, s) {
		return newAttestationError("COSE_Sign1 signature verification failed")
	}
	return nil
}

func verifyPCRMeasurements(pcrs map[int][]byte, expected map[string]string) error {
	keys := make([]string, 0, len(expected))
	for k := range expected {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	for _, key := range keys {
		if key == "pcr8_service_name" {
			pcr8, ok := pcrs[8]
			if !ok || subtle.ConstantTimeCompare(pcr8, ZeroPCRBytes[:]) == 1 {
				return newAttestationError("attestation missing non-zero PCR8 for service binding")
			}
			continue
		}
		idx, _ := strconv.Atoi(key[3:])
		actual, ok := pcrs[idx]
		if !ok {
			return newAttestationErrorf("attestation missing required %s", key)
		}
		if subtle.ConstantTimeCompare(actual, ZeroPCRBytes[:]) == 1 {
			return newAttestationErrorf("attestation %s is all-zero debug measurement", key)
		}
		wantBytes, err := hex.DecodeString(expected[key])
		if err != nil || subtle.ConstantTimeCompare(actual, wantBytes) != 1 {
			return newAttestationErrorf("attestation %s measurement mismatch", key)
		}
	}
	return nil
}
