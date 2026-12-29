// Package recipienttest provides the offline attestation recipient that test
// suites run inside a real confidential.PooledGuest. It pairs with
// readerclient.TestEnvelopes and cannot attest hardware, so only tests may import it.
package recipienttest

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
)

// Recipient implements confidential.PooledRecipient with a fresh in-memory RSA key.
type Recipient struct {
	mu         sync.Mutex
	key        *rsa.PrivateKey
	pubDER     []byte
	prepared   bool
	bound      bool
	boundRun   string
	boundVault string
	pcr16      func(run, vault string) (string, error)
}

// New returns an unprepared recipient. Callers pass readerclient.ExpectedTestPCR16,
// because readerclient's own tests use this package and it cannot import readerclient.
func New(pcr16 func(run, vault string) (string, error)) (*Recipient, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &Recipient{key: key, pubDER: pubDER, pcr16: pcr16}, nil
}

func (r *Recipient) Prepare(context.Context) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.prepared || r.bound {
		return nil, errors.New("already prepared")
	}
	r.prepared = true
	return append([]byte(nil), r.pubDER...), nil
}

func (r *Recipient) Bind(_ context.Context, run, vault string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.prepared || r.bound {
		return errors.New("not bindable")
	}
	r.bound = true
	r.boundRun = run
	r.boundVault = vault
	return nil
}

func (r *Recipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.bound {
		return nil, nil, errors.New("not bound")
	}
	pcr16, err := r.pcr16(r.boundRun, r.boundVault)
	if err != nil {
		return nil, nil, err
	}
	doc, err := json.Marshal(map[string]any{
		"test_only":    true,
		"pooled":       true,
		"nonce":        base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key":   base64.StdEncoding.EncodeToString(r.pubDER),
		"run":          r.boundRun,
		"vault":        r.boundVault,
		"pcr16":        pcr16,
		"pcr16_locked": true,
	})
	if err != nil {
		return nil, nil, err
	}
	return doc, append([]byte(nil), r.pubDER...), nil
}

func (r *Recipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.key, envelope, []byte("rhizome-cloudproto-test-envelope-v1"))
	if err != nil || len(plain) != 32 {
		return [32]byte{}, errors.New("unwrap failed")
	}
	var out [32]byte
	copy(out[:], plain)
	return out, nil
}

func (r *Recipient) Close() error { return nil }
