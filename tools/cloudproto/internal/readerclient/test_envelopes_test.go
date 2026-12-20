package readerclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func makeTestDoc(t *testing.T, priv *rsa.PrivateKey, nonce []byte, run, vault string, overrides map[string]any) ([]byte, []byte) {
	t.Helper()
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal RSA pub: %v", err)
	}
	pcr16, err := ExpectedTestPCR16(run, vault)
	if err != nil {
		t.Fatalf("expected pcr16: %v", err)
	}
	payload := map[string]any{
		"test_only":    true,
		"pooled":       true,
		"nonce":        base64.StdEncoding.EncodeToString(nonce),
		"public_key":   base64.StdEncoding.EncodeToString(pubDER),
		"run":          run,
		"vault":        vault,
		"pcr16":        pcr16,
		"pcr16_locked": true,
	}
	for k, v := range overrides {
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal synthetic doc: %v", err)
	}
	return raw, pubDER
}

func TestTestEnvelopesBindingAndTwoStageWrap(t *testing.T) {
	t.Parallel()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	var key [32]byte
	_, _ = rand.Read(key[:])
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)

	doc, pubDER := makeTestDoc(t, priv, nonce, "run-1", "alpha", nil)
	attest, wrap := TestEnvelopes("run-1", "alpha", key)

	var assign hosted.Assignment
	assign.Attest = attest
	assign.Wrap = wrap

	ctx := context.Background()
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)

	if _, err := assign.Wrap(ctx, doc, secret); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("wrap before attest: got %v, want hosted.ErrDenied", err)
	}
	if err := assign.Attest(ctx, nonce, doc, pubDER); err != nil {
		t.Fatalf("attest failed: %v", err)
	}
	if err := assign.Attest(ctx, nonce, doc, pubDER); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("repeated attest: got %v, want ErrAuthentication", err)
	}
	if _, err := assign.Wrap(ctx, doc, nil); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("skipping stage 1 wrap: got %v, want hosted.ErrDenied", err)
	}
	if _, err := assign.Wrap(ctx, append([]byte("x"), doc...), secret); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("wrong doc on stage 1 wrap: got %v, want hosted.ErrDenied", err)
	}

	env1, err := assign.Wrap(ctx, doc, secret)
	if err != nil {
		t.Fatalf("stage 1 wrap failed: %v", err)
	}
	gotSecret, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, env1, []byte(testEnvelopeLabel))
	if err != nil || !bytes.Equal(gotSecret, secret) {
		t.Fatalf("stage 1 unwrap mismatch: err=%v", err)
	}

	if _, err := assign.Wrap(ctx, doc, secret); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("non-nil challenge at stage 2: got %v, want hosted.ErrDenied", err)
	}

	env2, err := assign.Wrap(ctx, doc, nil)
	if err != nil {
		t.Fatalf("stage 2 wrap failed: %v", err)
	}
	gotKey, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, env2, []byte(testEnvelopeLabel))
	if err != nil || !bytes.Equal(gotKey, key[:]) {
		t.Fatalf("stage 2 unwrap mismatch: err=%v", err)
	}

	if _, err := assign.Wrap(ctx, doc, nil); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("third wrap: got %v, want hosted.ErrDenied", err)
	}
}

func TestTestEnvelopesRejectsWrongBindingAndInvalidInputs(t *testing.T) {
	t.Parallel()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	var key [32]byte
	_, _ = rand.Read(key[:])
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	otherNonce := make([]byte, 32)
	_, _ = rand.Read(otherNonce)

	cases := []struct {
		name      string
		overrides map[string]any
	}{
		{"wrong_run", map[string]any{"run": "run-other"}},
		{"wrong_vault", map[string]any{"vault": "beta"}},
		{"zero_pcr16", map[string]any{"pcr16": string(bytes.Repeat([]byte("00"), 48))}},
		{"unlocked_pcr16", map[string]any{"pcr16_locked": false}},
		{"not_pooled", map[string]any{"pooled": false}},
		{"not_test_only", map[string]any{"test_only": false}},
		{"wrong_nonce", map[string]any{"nonce": base64.StdEncoding.EncodeToString(otherNonce)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, pubDER := makeTestDoc(t, priv, nonce, "run-1", "alpha", tc.overrides)
			attest, _ := TestEnvelopes("run-1", "alpha", key)
			if err := attest(context.Background(), nonce, doc, pubDER); !errors.Is(err, ErrAuthentication) {
				t.Fatalf("case %s: got %v, want ErrAuthentication", tc.name, err)
			}
		})
	}

	badAttest, badWrap := TestEnvelopes("bad/run", "alpha", key)
	doc, pubDER := makeTestDoc(t, priv, nonce, "run-1", "alpha", nil)
	if err := badAttest(context.Background(), nonce, doc, pubDER); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid run label attest: got %v, want ErrInvalidInput", err)
	}
	if _, err := badWrap(context.Background(), doc, nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid run label wrap: got %v, want ErrInvalidInput", err)
	}
}
