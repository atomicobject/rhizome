package attestation

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
)

func TestPinnedAWSNitroRootG1MatchesFixtureAndRejectsUntrustedRoot(t *testing.T) {
	fixturePath := filepath.Join("..", "fixtures", "aws_nitro_root_g1.pem")
	fixturePEM, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture pem: %v", err)
	}
	if strings.TrimSpace(string(fixturePEM)) != strings.TrimSpace(AWSNitroRootG1PEM) {
		t.Fatal("embedded AWSNitroRootG1PEM does not match fixtures/aws_nitro_root_g1.pem")
	}
	block, _ := pem.Decode(fixturePEM)
	if block == nil {
		t.Fatal("decode fixture PEM")
	}
	fixtureCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse fixture cert: %v", err)
	}

	root, err := PinnedAWSRootCertificate()
	if err != nil {
		t.Fatalf("PinnedAWSRootCertificate: %v", err)
	}
	if !bytes.Equal(fixtureCert.Raw, root.Raw) {
		t.Fatal("pinned root DER mismatch with fixture")
	}
	sum := sha256.Sum256(root.Raw)
	if hex.EncodeToString(sum[:]) != AWSNitroRootG1SHA256 {
		t.Fatalf("pinned root SHA-256 mismatch: %x", sum)
	}
	if root.Subject.CommonName != "aws.nitro-enclaves" {
		t.Fatalf("unexpected pinned root CN: %q", root.Subject.CommonName)
	}

	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("pinned-root-check-nonce")
	doc := signAttestationDocument(t, pki, signDocOptions{
		nonce:     nonce,
		publicKey: pubSPKI,
		pcrs:      map[int][]byte{0: mustHexBytes(t, testPCR0Hex)},
	})
	err = Verify(nonce, doc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, &VerifyOptions{Now: testBaseTime})
	if !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pinned root") {
		t.Fatalf("expected pinned root AttestationError, got %v", err)
	}
}

func TestVerifyAcceptsValidPCR0AndPCR17Documents(t *testing.T) {
	pki := buildTestPKI(t, &pkiOptions{
		numIntermediates:  2,
		intermPathLengths: []*int{intPtr(1), intPtr(0)},
	})
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("valid-challenge-nonce-01")
	pcrs := map[int][]byte{
		0:  mustHexBytes(t, testPCR0Hex),
		8:  mustHexBytes(t, testPCR8Hex),
		17: mustHexBytes(t, testPCR17Hex),
	}

	for _, tagged := range []bool{false, true} {
		name := "untagged"
		if tagged {
			name = "tagged18"
		}
		t.Run(name, func(t *testing.T) {
			doc := signAttestationDocument(t, pki, signDocOptions{
				nonce:     nonce,
				publicKey: pubSPKI,
				pcrs:      pcrs,
				tagged:    tagged,
			})
			opts := &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime}
			if err := Verify(nonce, doc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); err != nil {
				t.Fatalf("Verify PCR0 failed: %v", err)
			}
			if err := Verify(nonce, doc, pubSPKI, map[string]string{
				"pcr17":             testPCR17Hex,
				"pcr8_service_name": "ecs.amazonaws.com",
			}, opts); err != nil {
				t.Fatalf("Verify PCR17+service failed: %v", err)
			}
		})
	}
}

func TestVerifyRejectsCOSESignatureAndStructureTampering(t *testing.T) {
	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("nonce-cose-checks")
	pcrs := map[int][]byte{0: mustHexBytes(t, testPCR0Hex)}
	opts := &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime}
	meas := map[string]string{"pcr0": testPCR0Hex}

	valid := signAttestationDocument(t, pki, signDocOptions{nonce: nonce, publicKey: pubSPKI, pcrs: pcrs})

	if err := Verify(nonce, append(append([]byte(nil), valid...), 0x00), pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "trailing bytes") {
		t.Fatalf("expected trailing bytes error, got %v", err)
	}

	var cose []any
	if err := cbor.Unmarshal(valid, &cose); err != nil {
		t.Fatalf("unmarshal valid: %v", err)
	}
	badSig := append([]byte(nil), cose[3].([]byte)...)
	badSig[len(badSig)-1] ^= 0x01
	tamperedSig, _ := cbor.Marshal([]any{cose[0], cose[1], cose[2], badSig})
	if err := Verify(nonce, tamperedSig, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "signature verification failed") {
		t.Fatalf("expected signature verification failed, got %v", err)
	}

	zeroSig := make([]byte, 96)
	zeroSigDoc, _ := cbor.Marshal([]any{cose[0], cose[1], cose[2], zeroSig})
	if err := Verify(nonce, zeroSigDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "non-zero") {
		t.Fatalf("expected zero r/s rejection, got %v", err)
	}

	tamperedPayload := append([]byte(nil), cose[2].([]byte)...)
	tamperedPayload[len(tamperedPayload)-1] ^= 0x01
	tamperedPayloadDoc, _ := cbor.Marshal([]any{cose[0], cose[1], tamperedPayload, cose[3]})
	if err := Verify(nonce, tamperedPayloadDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) {
		t.Fatalf("expected tampered payload rejection, got %v", err)
	}

	wrongTagDoc, _ := cbor.Marshal(cbor.Tag{Number: 17, Content: cose})
	if err := Verify(nonce, wrongTagDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "CBOR tag") {
		t.Fatalf("tag 17: expected CBOR tag rejection, got %v", err)
	}
	rfc3339TagDoc, _ := cbor.Marshal(cbor.Tag{Number: 0, Content: "2026-12-16T17:00:00Z"})
	if err := Verify(nonce, rfc3339TagDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "CBOR tag") {
		t.Fatalf("tag 0: expected CBOR tag rejection, got %v", err)
	}
	inadmissibleTagDoc, _ := cbor.Marshal(cbor.Tag{Number: 0, Content: cose})
	if err := Verify(nonce, inadmissibleTagDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) {
		t.Fatalf("inadmissible tag 0: expected AttestationError, got %v", err)
	}

	badAlgDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs, protectedMap: map[int]any{1: -7},
	})
	if err := Verify(nonce, badAlgDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "ES384") {
		t.Fatalf("expected ES384 rejection, got %v", err)
	}

	nonEmptyUnprot := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs, unprotected: map[any]any{4: []byte("kid")},
	})
	if err := Verify(nonce, nonEmptyUnprot, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "unprotected header") {
		t.Fatalf("expected unprotected header rejection, got %v", err)
	}

	// Duplicate CBOR map key {1: -35, 1: -35} in protected header must be rejected.
	dupProtected := []byte{0xa2, 0x01, 0x38, 0x22, 0x01, 0x38, 0x22}
	dupDoc, _ := cbor.Marshal([]any{dupProtected, map[any]any{}, cose[2], cose[3]})
	if err := Verify(nonce, dupDoc, pubSPKI, meas, opts); !errors.Is(err, ErrAttestation) {
		t.Fatalf("expected duplicate CBOR map key rejection, got %v", err)
	}
}

func TestVerifyRejectsTimeNoncePublicKeyAndPCRMismatches(t *testing.T) {
	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	_, otherPubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("fresh-nonce-1234")
	pcrs := map[int][]byte{
		0:  mustHexBytes(t, testPCR0Hex),
		17: mustHexBytes(t, testPCR17Hex),
		8:  mustHexBytes(t, testPCR8Hex),
	}
	opts := &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime}

	oldDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs,
		timestampMs: testBaseTime.Add(-301 * time.Second).UnixMilli(),
	})
	if err := Verify(nonce, oldDoc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("expected too old error, got %v", err)
	}

	futureDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs,
		timestampMs: testBaseTime.Add(31 * time.Second).UnixMilli(),
	})
	if err := Verify(nonce, futureDoc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "future") {
		t.Fatalf("expected future error, got %v", err)
	}

	validDoc := signAttestationDocument(t, pki, signDocOptions{nonce: nonce, publicKey: pubSPKI, pcrs: pcrs})

	if err := Verify([]byte("different-nonce"), validDoc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "nonce mismatch") {
		t.Fatalf("expected nonce mismatch, got %v", err)
	}
	if err := Verify(nonce, validDoc, otherPubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "public_key mismatch") {
		t.Fatalf("expected public_key mismatch, got %v", err)
	}
	if err := Verify(nonce, validDoc, pubSPKI, map[string]string{"pcr0": testWrongPCRHex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pcr0 measurement mismatch") {
		t.Fatalf("expected pcr0 mismatch, got %v", err)
	}
	if err := Verify(nonce, validDoc, pubSPKI, map[string]string{"pcr17": testWrongPCRHex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pcr17 measurement mismatch") {
		t.Fatalf("expected pcr17 mismatch, got %v", err)
	}

	debugDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{
			0:  mustHexBytes(t, testDebugZeroPCRHex),
			17: mustHexBytes(t, testPCR17Hex),
			8:  mustHexBytes(t, testDebugZeroPCRHex),
		},
	})
	if err := Verify(nonce, debugDoc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "all-zero debug") {
		t.Fatalf("expected all-zero debug rejection, got %v", err)
	}
	if err := Verify(nonce, debugDoc, pubSPKI, map[string]string{
		"pcr17": testPCR17Hex, "pcr8_service_name": "ecs.amazonaws.com",
	}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "PCR8") {
		t.Fatalf("expected PCR8 rejection, got %v", err)
	}

	missingPCRDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex)},
	})
	if err := Verify(nonce, missingPCRDoc, pubSPKI, map[string]string{"pcr17": testPCR17Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "missing required pcr17") {
		t.Fatalf("expected missing required pcr17, got %v", err)
	}

	unknownFieldDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs,
		payloadOverrides: map[string]any{"unexpected_field": []byte("x")},
	})
	if err := Verify(nonce, unknownFieldDoc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "unexpected attestation payload fields") {
		t.Fatalf("expected unknown field error, got %v", err)
	}

	missingFieldDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs,
		payloadOverrides: map[string]any{"module_id": payloadDeleteSentinel},
	})
	if err := Verify(nonce, missingFieldDoc, pubSPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "missing attestation payload fields") {
		t.Fatalf("expected missing field error, got %v", err)
	}

	ecKey, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	ecPubDER, _ := x509.MarshalPKIXPublicKey(&ecKey.PublicKey)
	if err := Verify(nonce, validDoc, ecPubDER, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "RSA public key") {
		t.Fatalf("expected RSA public key rejection, got %v", err)
	}

	_, smallRSASPKI := generateRSAKeypair(t, 1024)
	smallDoc := signAttestationDocument(t, pki, signDocOptions{nonce: nonce, publicKey: smallRSASPKI, pcrs: pcrs})
	if err := Verify(nonce, smallDoc, smallRSASPKI, map[string]string{"pcr0": testPCR0Hex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "2048 bits") {
		t.Fatalf("expected 2048 bits rejection, got %v", err)
	}
}

func TestVerifyRejectsInvalidCertificateChains(t *testing.T) {
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("cert-chain-nonce")
	pcrs := map[int][]byte{0: mustHexBytes(t, testPCR0Hex)}
	meas := map[string]string{"pcr0": testPCR0Hex}

	cases := []struct {
		name      string
		pkiOpts   pkiOptions
		useSHA256 bool
		wantSub   string
	}{
		{"expired_leaf", pkiOptions{numIntermediates: 2, leafNotAfter: testBaseTime.Add(-time.Minute)}, false, "validity period"},
		{"future_leaf", pkiOptions{numIntermediates: 2, leafNotBefore: testBaseTime.Add(time.Minute)}, false, "validity period"},
		{"bad_pathlen", pkiOptions{numIntermediates: 2, intermPathLengths: []*int{intPtr(0), intPtr(0)}}, false, "pathLenConstraint"},
		{"ca_leaf", pkiOptions{numIntermediates: 2, leafIsCA: true}, false, "must not be a CA"},
		{"non_ca_interm", pkiOptions{numIntermediates: 1, intermNotCA: true}, false, "not a CA"},
		{"no_certsign_interm", pkiOptions{numIntermediates: 1, intermNoCertSign: true}, false, "keyCertSign"},
		{"no_digsig_leaf", pkiOptions{numIntermediates: 2, leafNoDigitalSig: true}, false, "digitalSignature"},
		{"missing_ku_leaf", pkiOptions{numIntermediates: 2, leafOmitKeyUsage: true}, false, "missing KeyUsage"},
		{"p256_leaf", pkiOptions{numIntermediates: 2, leafCurve: elliptic.P256()}, true, "96 bytes"},
		{
			"unsupported_critical_ext",
			pkiOptions{
				numIntermediates:  2,
				leafExtraCritical: &pkix.Extension{Id: asn1.ObjectIdentifier{1, 2, 3, 4, 5, 6, 7}, Critical: true, Value: []byte{0x05, 0x00}},
			},
			false,
			"critical certificate extension",
		},
		{"aki_mismatch", pkiOptions{numIntermediates: 2, leafAKIOverride: bytes.Repeat([]byte{0x00}, 20)}, false, "AKI"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pki := buildTestPKI(t, &tc.pkiOpts)
			doc := signAttestationDocument(t, pki, signDocOptions{
				nonce: nonce, publicKey: pubSPKI, pcrs: pcrs, useSHA256: tc.useSHA256,
			})
			err := Verify(nonce, doc, pubSPKI, meas, &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime})
			if !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("%s: expected AttestationError containing %q, got %v", tc.name, tc.wantSub, err)
			}
		})
	}

	goodPKI := buildTestPKI(t, nil)
	bundle := goodPKI.cabundleDER()
	reversed := make([][]byte, len(bundle))
	for i := range bundle {
		reversed[i] = bundle[len(bundle)-1-i]
	}
	revDoc := signAttestationDocument(t, goodPKI, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs, cabundleOverride: reversed,
	})
	if err := Verify(nonce, revDoc, pubSPKI, meas, &VerifyOptions{RootCert: goodPKI.rootCert, Now: testBaseTime}); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pinned root") {
		t.Fatalf("expected pinned root mismatch on reversed bundle, got %v", err)
	}

	dupBundle := append([][]byte{goodPKI.rootCert.Raw}, bundle...)
	dupDoc := signAttestationDocument(t, goodPKI, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs, cabundleOverride: dupBundle,
	})
	if err := Verify(nonce, dupDoc, pubSPKI, meas, &VerifyOptions{RootCert: goodPKI.rootCert, Now: testBaseTime}); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "duplicate certificates") {
		t.Fatalf("expected duplicate certificates error, got %v", err)
	}

	// P-256 leaf with a 96-byte signature must fail the explicit EC P-384 curve check.
	p256PKI := buildTestPKI(t, &pkiOptions{numIntermediates: 2, leafCurve: elliptic.P256()})
	p256Doc := signAttestationDocument(t, p256PKI, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs, useSHA256: true,
	})
	var p256Cose []any
	_ = cbor.Unmarshal(p256Doc, &p256Cose)
	paddedSig := append(p256Cose[3].([]byte), make([]byte, 32)...)
	p256PaddedDoc, _ := cbor.Marshal([]any{p256Cose[0], p256Cose[1], p256Cose[2], paddedSig})
	if err := Verify(nonce, p256PaddedDoc, pubSPKI, meas, &VerifyOptions{RootCert: p256PKI.rootCert, Now: testBaseTime}); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "EC P-384") {
		t.Fatalf("expected EC P-384 leaf curve rejection, got %v", err)
	}

	// Document timestamp before leaf NotBefore must fail even when check time is inside leaf validity.
	docTimePKI := buildTestPKI(t, &pkiOptions{numIntermediates: 2, leafNotBefore: testBaseTime.Add(-time.Minute)})
	earlyDoc := signAttestationDocument(t, docTimePKI, signDocOptions{
		nonce: nonce, publicKey: pubSPKI, pcrs: pcrs,
		timestampMs: testBaseTime.Add(-2 * time.Minute).UnixMilli(),
	})
	if err := Verify(nonce, earlyDoc, pubSPKI, meas, &VerifyOptions{RootCert: docTimePKI.rootCert, Now: testBaseTime}); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "validity period") {
		t.Fatalf("expected docTime validity period rejection, got %v", err)
	}
}

func TestCanonicalVaultBindingAndExpectedPCR16(t *testing.T) {
	binding, err := VaultBindingBytes(testRunID, testVaultID)
	if err != nil {
		t.Fatalf("VaultBindingBytes: %v", err)
	}
	var want []byte
	for _, part := range []string{VaultBindingDomain, testRunID, testVaultID} {
		want = binary.BigEndian.AppendUint32(want, uint32(len(part)))
		want = append(want, part...)
	}
	if !bytes.Equal(binding, want) {
		t.Fatalf("binding mismatch:\ngot  %x\nwant %x", binding, want)
	}

	b1, err := VaultBindingBytes("ab", "c")
	if err != nil {
		t.Fatalf("b1: %v", err)
	}
	b2, err := VaultBindingBytes("a", "bc")
	if err != nil {
		t.Fatalf("b2: %v", err)
	}
	if bytes.Equal(b1, b2) {
		t.Fatal("length-prefixed binding must not collide")
	}
	p1, _ := ExpectedPCR16("ab", "c")
	p2, _ := ExpectedPCR16("a", "bc")
	if p1 == p2 {
		t.Fatal("PCR16 digests must not collide")
	}

	pcr16Alpha, err := ExpectedPCR16(testRunID, testVaultID)
	if err != nil {
		t.Fatalf("ExpectedPCR16 alpha: %v", err)
	}
	pcr16Beta, err := ExpectedPCR16(testRunID, testOtherVaultID)
	if err != nil {
		t.Fatalf("ExpectedPCR16 beta: %v", err)
	}
	if pcr16Alpha == pcr16Beta || pcr16Alpha == testDebugZeroPCRHex || len(pcr16Alpha) != 96 {
		t.Fatalf("unexpected PCR16 values alpha=%s beta=%s", pcr16Alpha, pcr16Beta)
	}
	rawPCR16, _ := ExpectedPCR16Bytes(testRunID, testVaultID)
	h := sha512.New384()
	h.Write(ZeroPCRBytes[:])
	h.Write(binding)
	if !bytes.Equal(rawPCR16[:], h.Sum(nil)) {
		t.Fatal("ExpectedPCR16Bytes does not match SHA-384(0^48 || binding)")
	}

	for _, bad := range []string{"", ".", "..", "has space", "bad\nchar", strings.Repeat("x", 129)} {
		if _, err := VaultBindingBytes(bad, testVaultID); err == nil {
			t.Fatalf("expected error for invalid run %q", bad)
		}
		if _, err := VaultBindingBytes(testRunID, bad); err == nil {
			t.Fatalf("expected error for invalid vault %q", bad)
		}
	}
}

func TestVerifyPooledChecksPCR0AndLockedPCR16(t *testing.T) {
	pki := buildTestPKI(t, nil)
	_, pubSPKI := generateRSAKeypair(t, 2048)
	nonce := []byte("pooled-verify-nonce-01")
	pcr16Alpha, _ := ExpectedPCR16(testRunID, testVaultID)
	opts := &VerifyOptions{RootCert: pki.rootCert, Now: testBaseTime}

	validDoc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{
			0:  mustHexBytes(t, testPCR0Hex),
			16: mustHexBytes(t, pcr16Alpha),
		},
	})
	verified, err := VerifyPooled(nonce, validDoc, pubSPKI, testRunID, testVaultID, testPCR0Hex, nil, opts)
	if err != nil {
		t.Fatalf("VerifyPooled failed: %v", err)
	}
	if verified["pcr0"] != testPCR0Hex || verified["pcr16"] != pcr16Alpha || len(verified) != 2 {
		t.Fatalf("unexpected verified measurements: %v", verified)
	}

	if _, err := VerifyPooled(nonce, validDoc, pubSPKI, testRunID, testOtherVaultID, testPCR0Hex, nil, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pcr16 measurement mismatch") {
		t.Fatalf("wrong vault: expected pcr16 mismatch, got %v", err)
	}
	if _, err := VerifyPooled(nonce, validDoc, pubSPKI, testOtherRunID, testVaultID, testPCR0Hex, nil, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pcr16 measurement mismatch") {
		t.Fatalf("wrong run: expected pcr16 mismatch, got %v", err)
	}
	if _, err := VerifyPooled(nonce, validDoc, pubSPKI, testRunID, testVaultID, testWrongPCRHex, nil, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "pcr0 measurement mismatch") {
		t.Fatalf("wrong pcr0: expected pcr0 mismatch, got %v", err)
	}

	zeroPCR16Doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex), 16: mustHexBytes(t, testDebugZeroPCRHex)},
	})
	if _, err := VerifyPooled(nonce, zeroPCR16Doc, pubSPKI, testRunID, testVaultID, testPCR0Hex, nil, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "all-zero debug") {
		t.Fatalf("zero pcr16: expected all-zero debug error, got %v", err)
	}

	missingPCR16Doc := signAttestationDocument(t, pki, signDocOptions{
		nonce: nonce, publicKey: pubSPKI,
		pcrs: map[int][]byte{0: mustHexBytes(t, testPCR0Hex)},
	})
	if _, err := VerifyPooled(nonce, missingPCR16Doc, pubSPKI, testRunID, testVaultID, testPCR0Hex, nil, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "missing required pcr16") {
		t.Fatalf("missing pcr16: expected missing required pcr16, got %v", err)
	}

	if _, err := VerifyPooled(nonce, validDoc, pubSPKI, testRunID, testVaultID, testPCR0Hex, map[string]string{"pcr16": testWrongPCRHex}, opts); !errors.Is(err, ErrAttestation) || !strings.Contains(err.Error(), "cannot override canonical pcr16") {
		t.Fatalf("override pcr16: expected override rejection, got %v", err)
	}
}
