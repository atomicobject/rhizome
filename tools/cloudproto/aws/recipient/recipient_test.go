package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
)

type fakeAttester struct {
	nonces     [][]byte
	publicKeys [][]byte
	doc        []byte
	err        error
}

func (f *fakeAttester) Attest(nonce, publicKey []byte) ([]byte, error) {
	f.nonces = append(f.nonces, append([]byte(nil), nonce...))
	f.publicKeys = append(f.publicKeys, append([]byte(nil), publicKey...))
	if f.err != nil {
		return nil, f.err
	}
	if len(f.doc) > 0 {
		return append([]byte(nil), f.doc...), nil
	}
	return append([]byte("doc:"), nonce...), nil
}

func (f *fakeAttester) Close() error { return nil }

func mustGenerateRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return priv
}

func tlv(tag byte, body []byte) []byte {
	out := []byte{tag}
	out = append(out, encodeDERLength(len(body))...)
	return append(out, body...)
}

func tlvIndef(tag byte, chunks ...[]byte) []byte {
	out := []byte{tag, 0x80}
	for _, c := range chunks {
		out = append(out, c...)
	}
	return append(out, 0x00, 0x00)
}

func tlvNonMinimalLen(tag byte, body []byte) []byte {
	n := len(body)
	out := []byte{tag, 0x82, byte(n >> 8), byte(n & 0xff)}
	return append(out, body...)
}

func mustMarshalOID(t *testing.T, oid asn1.ObjectIdentifier) []byte {
	t.Helper()
	raw, err := asn1.Marshal(oid)
	if err != nil {
		t.Fatalf("marshal oid: %v", err)
	}
	return raw
}

func buildSyntheticBEREnvelopedData(
	t *testing.T,
	pub *rsa.PublicKey,
	plaintext []byte,
	useIndefinite bool,
	useSKI bool,
	includeNullDigestParams bool,
	includeExplicitPSource bool,
	useNonMinimalIVLen bool,
) []byte {
	t.Helper()

	cek := make([]byte, 32)
	iv := make([]byte, 16)
	if _, err := rand.Read(cek); err != nil {
		t.Fatalf("rand cek: %v", err)
	}
	if _, err := rand.Read(iv); err != nil {
		t.Fatalf("rand iv: %v", err)
	}

	encCEK, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, cek, nil)
	if err != nil {
		t.Fatalf("encrypt cek: %v", err)
	}

	padLen := aes.BlockSize - (len(plaintext) % aes.BlockSize)
	padded := make([]byte, len(plaintext)+padLen)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatalf("new cipher: %v", err)
	}
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)

	sha256AlgBody := mustMarshalOID(t, oidSHA256)
	if includeNullDigestParams {
		sha256AlgBody = append(sha256AlgBody, 0x05, 0x00)
	}
	sha256Alg := tlv(0x30, sha256AlgBody)

	mgf1Alg := tlv(0x30, append(mustMarshalOID(t, oidMGF1), sha256Alg...))
	oaepParamsBody := append(tlv(0xA0, sha256Alg), tlv(0xA1, mgf1Alg)...)
	if includeExplicitPSource {
		pSourceAlg := tlv(0x30, append(mustMarshalOID(t, oidPSpecified), tlv(0x04, nil)...))
		oaepParamsBody = append(oaepParamsBody, tlv(0xA2, pSourceAlg)...)
	}
	keyEncAlg := tlv(0x30, append(mustMarshalOID(t, oidRSAESOAEP), tlv(0x30, oaepParamsBody)...))

	var ktriVersion, rid []byte
	if useSKI {
		ktriVersion = []byte{0x02, 0x01, 0x02}
		rid = tlv(0x80, []byte("aws-kms-ski-01234567"))
	} else {
		ktriVersion = []byte{0x02, 0x01, 0x00}
		rid = tlv(0x30, append(tlv(0x30, nil), []byte{0x02, 0x01, 0x01}...))
	}

	ktriBody := bytes.Join([][]byte{ktriVersion, rid, keyEncAlg, tlv(0x04, encCEK)}, nil)
	recipientInfos := tlv(0x31, tlv(0x30, ktriBody))

	var ivTLV []byte
	if useNonMinimalIVLen {
		ivTLV = tlvNonMinimalLen(0x04, iv)
	} else {
		ivTLV = tlv(0x04, iv)
	}
	contentEncAlg := tlv(0x30, append(mustMarshalOID(t, oidAES256CBC), ivTLV...))

	var encContent []byte
	if useIndefinite {
		split1 := min(7, len(ciphertext))
		split2 := min(split1+19, len(ciphertext))
		chunk1 := tlv(0x04, ciphertext[:split1])
		chunk2 := tlv(0x04, ciphertext[split1:split2])
		chunk3 := tlvIndef(0x24, tlv(0x04, ciphertext[split2:]))
		encContent = tlvIndef(0xA0, chunk1, chunk2, chunk3)
	} else {
		encContent = tlv(0x80, ciphertext)
	}

	var encContentInfo, envData, contentWrapper, contentInfo []byte
	envVersion := []byte{0x02, 0x01, 0x00}
	if useSKI {
		envVersion = []byte{0x02, 0x01, 0x02}
	}
	if useIndefinite {
		encContentInfo = tlvIndef(0x30, mustMarshalOID(t, oidData), contentEncAlg, encContent)
		envData = tlvIndef(0x30, envVersion, recipientInfos, encContentInfo)
		contentWrapper = tlvIndef(0xA0, envData)
		contentInfo = tlvIndef(0x30, mustMarshalOID(t, oidEnvelopedData), contentWrapper)
	} else {
		encContentInfo = tlv(0x30, bytes.Join([][]byte{mustMarshalOID(t, oidData), contentEncAlg, encContent}, nil))
		envData = tlv(0x30, bytes.Join([][]byte{envVersion, recipientInfos, encContentInfo}, nil))
		contentWrapper = tlv(0xA0, envData)
		contentInfo = tlv(0x30, append(mustMarshalOID(t, oidEnvelopedData), contentWrapper...))
	}
	return contentInfo
}

func generateSelfSignedCertPEM(t *testing.T, priv *rsa.PrivateKey) []byte {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "recipient-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create self-signed cert: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func encryptWithOpenSSL(t *testing.T, certPEM []byte, plaintext []byte, cipherFlag string, stream bool, oaepMD string) []byte {
	t.Helper()
	opensslPath, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not installed")
	}
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	inFile := filepath.Join(dir, "plain.bin")
	outFile := filepath.Join(dir, "env.cms")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(inFile, plaintext, 0o600); err != nil {
		t.Fatalf("write plain: %v", err)
	}
	args := []string{"cms", "-encrypt", "-binary"}
	if stream {
		args = append(args, "-stream")
	}
	args = append(args,
		cipherFlag,
		"-outform", "DER",
		"-in", inFile,
		"-out", outFile,
		"-recip", certFile,
	)
	if oaepMD != "" {
		args = append(args,
			"-keyopt", "rsa_padding_mode:oaep",
			"-keyopt", "rsa_oaep_md:"+oaepMD,
			"-keyopt", "rsa_mgf1_md:"+oaepMD,
		)
	}
	cmd := exec.Command(opensslPath, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("openssl cms encrypt (%v): %v\n%s", args, err, string(out))
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read cms: %v", err)
	}
	return raw
}

func TestNSMCBORWireEncodingAndDecoding(t *testing.T) {
	nonce := []byte("challenge-nonce-1234567890")
	pub := []byte{0x30, 0x82, 0x01, 0x22, 0xAA, 0xBB}

	encoded, err := encodeAttestationRequest(nonce, pub)
	if err != nil {
		t.Fatalf("encodeAttestationRequest: %v", err)
	}

	var rawMap map[string]map[string]any
	if err := cbor.Unmarshal(encoded, &rawMap); err != nil {
		t.Fatalf("unmarshal encoded cbor: %v", err)
	}
	att, ok := rawMap["Attestation"]
	if !ok {
		t.Fatalf("expected Attestation key in CBOR map, got %v", rawMap)
	}
	if att["user_data"] != nil {
		t.Fatalf("expected null user_data, got %#v", att["user_data"])
	}
	if !bytes.Equal(att["nonce"].([]byte), nonce) {
		t.Fatalf("nonce mismatch in CBOR request")
	}
	if !bytes.Equal(att["public_key"].([]byte), pub) {
		t.Fatalf("public_key mismatch in CBOR request")
	}

	if _, err := encodeAttestationRequest(nil, pub); err == nil {
		t.Fatal("expected error for empty nonce")
	}
	if _, err := encodeAttestationRequest(make([]byte, maxNSMNonceBytes+1), pub); err == nil {
		t.Fatal("expected error for oversized nonce")
	}
	if _, err := encodeAttestationRequest(nonce, nil); err == nil {
		t.Fatal("expected error for empty public_key")
	}

	expectedDoc := []byte{0x84, 0x43, 0xa1, 0x01, 0x38, 0x22}
	respBytes, err := cbor.Marshal(map[string]any{
		"Attestation": map[string]any{"document": expectedDoc},
	})
	if err != nil {
		t.Fatalf("marshal fake response: %v", err)
	}
	gotDoc, err := decodeAttestationResponse(respBytes)
	if err != nil || !bytes.Equal(gotDoc, expectedDoc) {
		t.Fatalf("decodeAttestationResponse mismatch: err=%v got=%x", err, gotDoc)
	}

	errRespBytes, _ := cbor.Marshal(map[string]any{"Error": "InvalidArgument"})
	if _, err := decodeAttestationResponse(errRespBytes); err == nil || !strings.Contains(err.Error(), "InvalidArgument") {
		t.Fatalf("expected nsm error propagation, got %v", err)
	}

	trailing := append(append([]byte(nil), respBytes...), 0x00)
	if _, err := decodeAttestationResponse(trailing); err == nil {
		t.Fatal("expected trailing bytes error")
	}
}

func TestDecryptCMSEnvelopeSyntheticBERAndDER(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("rand secret: %v", err)
	}

	cases := []struct {
		name              string
		useIndefinite     bool
		useSKI            bool
		includeNullDigest bool
		includePSource    bool
		nonMinimalIV      bool
	}{
		{"kms_ber_indefinite_ski_explicit_null_psource", true, true, true, true, true},
		{"kms_ber_indefinite_issuer_omitted_null", true, false, false, false, false},
		{"kms_der_ski", false, true, true, false, false},
		{"kms_der_issuer", false, false, false, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := buildSyntheticBEREnvelopedData(
				t,
				&priv.PublicKey,
				secret,
				tc.useIndefinite,
				tc.useSKI,
				tc.includeNullDigest,
				tc.includePSource,
				tc.nonMinimalIV,
			)
			got, err := decryptCMSEnvelope(priv, env)
			if err != nil {
				t.Fatalf("decryptCMSEnvelope failed: %v", err)
			}
			if !bytes.Equal(got, secret) {
				t.Fatalf("decrypted secret mismatch")
			}
		})
	}
}

func TestDecryptCMSEnvelopeOpenSSLInterop(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	certPEM := generateSelfSignedCertPEM(t, priv)
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("rand secret: %v", err)
	}

	for _, tc := range []struct {
		name       string
		cipherFlag string
		stream     bool
	}{
		{"aes256_cbc_ber_stream", "-aes-256-cbc", true},
		{"aes256_cbc_der", "-aes-256-cbc", false},
		{"aes256_gcm_ber_stream", "-aes-256-gcm", true},
		{"aes256_gcm_der", "-aes-256-gcm", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := encryptWithOpenSSL(t, certPEM, secret, tc.cipherFlag, tc.stream, "sha256")
			got, err := decryptCMSEnvelope(priv, env)
			if err != nil {
				t.Fatalf("decrypt %s failed: %v", tc.name, err)
			}
			if !bytes.Equal(got, secret) {
				t.Fatalf("decrypted secret mismatch for %s", tc.name)
			}
		})
	}
}

func TestDecryptCMSEnvelopeRejections(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	otherPriv := mustGenerateRSAKey(t)
	certPEM := generateSelfSignedCertPEM(t, priv)
	secret := bytes.Repeat([]byte{0x42}, 32)

	validBER := buildSyntheticBEREnvelopedData(t, &priv.PublicKey, secret, true, true, true, true, false)

	if _, err := decryptCMSEnvelope(otherPriv, validBER); err == nil {
		t.Fatal("expected decryption with wrong private key to fail")
	}

	tampered := append([]byte(nil), validBER...)
	tampered[len(tampered)-12] ^= 0xff
	if _, err := decryptCMSEnvelope(priv, tampered); err == nil {
		t.Fatal("expected tampered ciphertext/padding to fail")
	}

	truncated := validBER[:len(validBER)-4]
	if _, err := decryptCMSEnvelope(priv, truncated); err == nil {
		t.Fatal("expected truncated BER without EOC to fail")
	}

	withTrailing := append(append([]byte(nil), validBER...), 0x05, 0x00)
	if _, err := decryptCMSEnvelope(priv, withTrailing); err == nil {
		t.Fatal("expected trailing bytes to fail")
	}

	indefPrimitive := []byte{0x04, 0x80, 0x01, 0x00, 0x00}
	if _, err := parseBER(indefPrimitive); err == nil {
		t.Fatal("expected indefinite length on primitive tag to fail")
	}

	deep := []byte{0x05, 0x00}
	for range maxASN1Depth + 5 {
		deep = tlv(0x30, deep)
	}
	if _, err := parseBER(deep); err == nil {
		t.Fatal("expected nesting depth overflow to fail")
	}

	for _, badLen := range []int{0, 16, 31, 33, 64} {
		badEnv := buildSyntheticBEREnvelopedData(t, &priv.PublicKey, make([]byte, badLen), true, true, false, false, false)
		if _, err := decryptCMSEnvelope(priv, badEnv); err == nil {
			t.Fatalf("expected plaintext length %d to be rejected", badLen)
		}
	}

	pkcs1v15Env := encryptWithOpenSSL(t, certPEM, secret, "-aes-256-cbc", true, "")
	if _, err := decryptCMSEnvelope(priv, pkcs1v15Env); err == nil {
		t.Fatal("expected PKCS#1 v1.5 envelope to be rejected")
	}

	oaepSHA1Env := encryptWithOpenSSL(t, certPEM, secret, "-aes-256-cbc", true, "sha1")
	if _, err := decryptCMSEnvelope(priv, oaepSHA1Env); err == nil {
		t.Fatal("expected OAEP-SHA1 envelope to be rejected")
	}
}

func TestServeProtocolRoundtripAndReuseSamePrivateKey(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	att := &fakeAttester{}
	svc, err := newRecipientService(att, priv)
	if err != nil {
		t.Fatalf("newRecipientService: %v", err)
	}

	nonce1 := []byte("first-challenge-nonce-01")
	nonce2 := []byte("second-challenge-nonce-02")
	vaultSecret := bytes.Repeat([]byte{0xA1}, 32)
	sessionSecret := bytes.Repeat([]byte{0x5C}, 32)

	env1 := buildSyntheticBEREnvelopedData(t, &priv.PublicKey, vaultSecret, true, true, true, true, false)
	env2 := buildSyntheticBEREnvelopedData(t, &priv.PublicKey, sessionSecret, true, false, false, false, true)

	lines := []string{
		mustJSON(t, map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce1)}),
		mustJSON(t, map[string]string{"envelope": base64.StdEncoding.EncodeToString(env1)}),
		mustJSON(t, map[string]string{"envelope": base64.StdEncoding.EncodeToString(env2)}),
		mustJSON(t, map[string]string{"nonce": base64.StdEncoding.EncodeToString(nonce2)}),
		`{}`,
		`{"nonce":"AA==","envelope":"AA=="}`,
		`{"nonce":"AA==","extra":1}`,
		`{"nonce":"not-valid-base64!"}`,
		`{"envelope":"AA=="}`,
	}

	var out bytes.Buffer
	if err := serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, svc); err != nil {
		t.Fatalf("serve failed: %v", err)
	}

	gotLines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(gotLines) != len(lines) {
		t.Fatalf("expected %d responses, got %d", len(lines), len(gotLines))
	}

	var r0 responseMessage
	mustUnmarshalJSON(t, gotLines[0], &r0)
	if r0.Error != "" {
		t.Fatalf("call 0 unexpected error: %s", r0.Error)
	}
	pubDER, err := base64.StdEncoding.DecodeString(r0.PublicKey)
	if err != nil {
		t.Fatalf("decode public_key: %v", err)
	}
	parsedPub, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatalf("parse returned SPKI public_key: %v", err)
	}
	rsaPub, ok := parsedPub.(*rsa.PublicKey)
	if !ok || rsaPub.N.Cmp(priv.N) != 0 {
		t.Fatal("returned SPKI public key does not match service private key")
	}
	doc0, err := base64.StdEncoding.DecodeString(r0.Document)
	if err != nil || !bytes.Equal(doc0, append([]byte("doc:"), nonce1...)) {
		t.Fatalf("unexpected document on call 0")
	}

	var r1, r2 responseMessage
	mustUnmarshalJSON(t, gotLines[1], &r1)
	mustUnmarshalJSON(t, gotLines[2], &r2)
	s1, err := base64.StdEncoding.DecodeString(r1.Secret)
	if err != nil || !bytes.Equal(s1, vaultSecret) {
		t.Fatalf("call 1 secret mismatch: err=%v resp=%+v", err, r1)
	}
	s2, err := base64.StdEncoding.DecodeString(r2.Secret)
	if err != nil || !bytes.Equal(s2, sessionSecret) {
		t.Fatalf("call 2 secret mismatch: err=%v resp=%+v", err, r2)
	}

	var r3 responseMessage
	mustUnmarshalJSON(t, gotLines[3], &r3)
	if r3.PublicKey != r0.PublicKey {
		t.Fatal("public_key changed between calls in same process")
	}
	if len(att.nonces) != 2 || !bytes.Equal(att.nonces[1], nonce2) {
		t.Fatalf("attester did not receive second nonce")
	}

	for i := 4; i < len(gotLines); i++ {
		var er responseMessage
		mustUnmarshalJSON(t, gotLines[i], &er)
		if er.Error == "" || er.Document != "" || er.PublicKey != "" || er.Secret != "" {
			t.Fatalf("call %d expected clean error response, got %+v", i, er)
		}
	}
}

func TestServeRejectsOversizedLine(t *testing.T) {
	priv := mustGenerateRSAKey(t)
	svc, err := newRecipientService(&fakeAttester{}, priv)
	if err != nil {
		t.Fatalf("newRecipientService: %v", err)
	}
	oversized := strings.Repeat("a", maxRequestLineBytes+16) + "\n"
	var out bytes.Buffer
	if err := serve(strings.NewReader(oversized), &out, svc); err == nil {
		t.Fatal("expected framing error for oversized request line")
	}
	if out.Len() != 0 {
		t.Fatal("expected no stdout on framing error")
	}
}

func TestBinaryRejectsCLIArgs(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "recipient")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build recipient: %v\n%s", err, string(out))
	}
	cmd := exec.Command(bin, "--unexpected-flag")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 on CLI args, got err=%v stderr=%s", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", stdout.String())
	}
}

type execSignerAttester struct {
	scriptPath string
}

func (a *execSignerAttester) Attest(nonce, publicKey []byte) ([]byte, error) {
	reqCBOR, err := encodeAttestationRequest(nonce, publicKey)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(a.scriptPath)
	cmd.Stdin = bytes.NewReader(reqCBOR)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, errors.New(strings.TrimSpace(stderr.String()))
	}
	return decodeAttestationResponse(stdout.Bytes())
}

func (a *execSignerAttester) Close() error { return nil }

func TestInteropServePipe(t *testing.T) {
	signer := os.Getenv("RECIPIENT_INTEROP_SIGNER")
	if signer == "" {
		t.Skip("RECIPIENT_INTEROP_SIGNER not set")
	}
	priv := mustGenerateRSAKey(t)
	svc, err := newRecipientService(&execSignerAttester{scriptPath: signer}, priv)
	if err != nil {
		t.Fatalf("newRecipientService: %v", err)
	}
	if err := serve(os.Stdin, os.Stdout, svc); err != nil {
		t.Fatalf("serve: %v", err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(b)
}

func mustUnmarshalJSON(t *testing.T, line string, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(line), dst); err != nil {
		t.Fatalf("unmarshal %q: %v", line, err)
	}
}
