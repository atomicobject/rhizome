package conformance_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

const testEnvelopeLabel = "rhizome-cloudproto-test-envelope-v1"

func TestMain(m *testing.M) {
	testcli.Main(m)
}

type probeRecord struct {
	query string
	body  []byte
}

func buildTestSnapshot(t *testing.T, cli, vault, rev string, count int) ([32]byte, []byte, []probeRecord) {
	t.Helper()
	key, ct, err := snapshot.Build(context.Background(), cli, vault, rev, count)
	if err != nil {
		t.Fatalf("snapshot.Build(%s, %s): %v", vault, rev, err)
	}
	probes := make([]probeRecord, 0, count)
	for i := range count {
		q, body := snapshot.Fixture(vault, rev, i)
		probes = append(probes, probeRecord{query: q, body: body})
	}
	return [32]byte(key), ct, probes
}

func noopAuthorize(context.Context) error { return nil }

func makeHostedAssignment(run, vault, rev, lease string, gen int64, key [32]byte, ct []byte) hosted.Assignment {
	attest, wrap := readerclient.TestEnvelopes(run, vault, key)
	return hosted.Assignment{
		Run:        run,
		Vault:      vault,
		Revision:   rev,
		Lease:      lease,
		Generation: gen,
		Ciphertext: ct,
		Attest:     attest,
		Wrap:       wrap,
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

type forwarderFunc func(ctx context.Context, assignment controlplane.Assignment, req controlplane.EncryptedEnvelope) (controlplane.EncryptedReply, error)

func (f forwarderFunc) Forward(ctx context.Context, assignment controlplane.Assignment, req controlplane.EncryptedEnvelope) (controlplane.EncryptedReply, error) {
	return f(ctx, assignment, req)
}

// inProcessTestRecipient implements confidential.PooledRecipient for offline
// conformance tests paired with readerclient.TestEnvelopes.
type inProcessTestRecipient struct {
	mu         sync.Mutex
	key        *rsa.PrivateKey
	pubDER     []byte
	prepared   bool
	bound      bool
	boundRun   string
	boundVault string
}

func newInProcessTestRecipient(t *testing.T) *inProcessTestRecipient {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa keygen: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal spki: %v", err)
	}
	return &inProcessTestRecipient{key: key, pubDER: pubDER}
}

func (r *inProcessTestRecipient) Prepare(context.Context) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.prepared || r.bound {
		return nil, errors.New("already prepared")
	}
	r.prepared = true
	return append([]byte(nil), r.pubDER...), nil
}

func (r *inProcessTestRecipient) Bind(_ context.Context, run, vault string) error {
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

func (r *inProcessTestRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.bound {
		return nil, nil, errors.New("not bound")
	}
	pcr16, err := readerclient.ExpectedTestPCR16(r.boundRun, r.boundVault)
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

func (r *inProcessTestRecipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.key, envelope, []byte(testEnvelopeLabel))
	if err != nil || len(plain) != 32 {
		return [32]byte{}, errors.New("unwrap failed")
	}
	var out [32]byte
	copy(out[:], plain)
	return out, nil
}

func (r *inProcessTestRecipient) Close() error { return nil }

// wireTap wraps an io.ReadWriteCloser and captures all bytes written in both
// directions so conformance tests can prove zero plaintext leakage on the wire.
type wireTap struct {
	inner io.ReadWriteCloser
	mu    sync.Mutex
	rx    bytes.Buffer
	tx    bytes.Buffer
}

func newWireTap(inner io.ReadWriteCloser) *wireTap {
	return &wireTap{inner: inner}
}

func (w *wireTap) Read(p []byte) (int, error) {
	n, err := w.inner.Read(p)
	if n > 0 {
		w.mu.Lock()
		_, _ = w.rx.Write(p[:n])
		w.mu.Unlock()
	}
	return n, err
}

func (w *wireTap) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.mu.Lock()
		_, _ = w.tx.Write(p)
		w.mu.Unlock()
	}
	return w.inner.Write(p)
}

func (w *wireTap) Close() error {
	return w.inner.Close()
}

func (w *wireTap) Snapshot() (rx, tx []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.rx.Bytes()...), append([]byte(nil), w.tx.Bytes()...)
}

func startRealPooledGuest(
	t *testing.T,
	routerPriv ed25519.PrivateKey,
	policyPub ed25519.PublicKey,
	bundleDigest string,
	nowFn func() time.Time,
) (*readerclient.Client, *wireTap) {
	t.Helper()
	rec := newInProcessTestRecipient(t)
	pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:        routerPriv.Public().(ed25519.PublicKey),
		PolicySigner:  policyPub,
		BundleDigest:  bundleDigest,
		Recipient:     rec,
		TmpDir:        t.TempDir(),
		VerifyScratch: func(string) error { return nil },
		Now:           nowFn,
	})
	if err != nil {
		t.Fatalf("NewPooledGuest: %v", err)
	}
	guestConn, clientConn := net.Pipe()
	tap := newWireTap(clientConn)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pg.ServeStdio(ctx, guestConn, guestConn)
		_ = guestConn.Close()
	}()

	t.Cleanup(func() {
		cancel()
		_ = tap.Close()
		_ = guestConn.Close()
		<-done
		_ = pg.Close()
	})

	guest, err := readerclient.New(context.Background(), tap, routerPriv)
	if err != nil {
		t.Fatalf("readerclient.New over real PooledGuest: %v", err)
	}
	t.Cleanup(func() { _ = guest.Close() })
	return guest.(*readerclient.Client), tap
}

// kmsKeyPolicy models an independent per-Particle AWS KMS key policy enforcing
// exact KeyARN, ParticleID, IssuerRoleARN, PCR0, and PCR16 before wrapping a
// DEK exclusively to the attested enclave's RSA recipient public key.
type kmsKeyPolicy struct {
	ParticleID    controlplane.ParticleID
	IssuerRoleARN string
	ExpectedPCR0  string
	ExpectedPCR16 string
	DEK           [32]byte
}

type simulatedKMS struct {
	mu       sync.Mutex
	policies map[string]kmsKeyPolicy
	calls    []controlplane.KMSWrapRequest
}

func newSimulatedKMS() *simulatedKMS {
	return &simulatedKMS{
		policies: make(map[string]kmsKeyPolicy),
	}
}

func (k *simulatedKMS) PutPolicy(keyARN string, pol kmsKeyPolicy) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.policies[keyARN] = pol
}

func (k *simulatedKMS) CallCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.calls)
}

func (k *simulatedKMS) WrapDEKForRecipient(_ context.Context, req controlplane.KMSWrapRequest) (controlplane.WrappedKeyEnvelope, error) {
	k.mu.Lock()
	k.calls = append(k.calls, req)
	pol, ok := k.policies[req.KeyARN]
	k.mu.Unlock()

	if !ok {
		return controlplane.WrappedKeyEnvelope{}, fmt.Errorf("kms: unknown key ARN %q", req.KeyARN)
	}
	if req.ParticleID != pol.ParticleID {
		return controlplane.WrappedKeyEnvelope{}, fmt.Errorf("kms: particle %q denied for key %q", req.ParticleID, req.KeyARN)
	}
	if req.IssuerRoleARN != pol.IssuerRoleARN {
		return controlplane.WrappedKeyEnvelope{}, fmt.Errorf("kms: caller role %q denied", req.IssuerRoleARN)
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(req.Attestation.PCR0)), []byte(strings.ToLower(pol.ExpectedPCR0))) != 1 {
		return controlplane.WrappedKeyEnvelope{}, errors.New("kms: PCR0 condition failed")
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(req.Attestation.PCR16)), []byte(strings.ToLower(pol.ExpectedPCR16))) != 1 {
		return controlplane.WrappedKeyEnvelope{}, errors.New("kms: PCR16 condition failed")
	}
	if len(req.RecipientPubKey) == 0 || !bytes.Equal(req.RecipientPubKey, req.Attestation.RecipientPubKey) {
		return controlplane.WrappedKeyEnvelope{}, errors.New("kms: recipient key missing or mismatched with attestation")
	}
	parsed, err := x509.ParsePKIXPublicKey(req.RecipientPubKey)
	if err != nil {
		return controlplane.WrappedKeyEnvelope{}, fmt.Errorf("kms: invalid recipient SPKI: %w", err)
	}
	rsaPub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return controlplane.WrappedKeyEnvelope{}, errors.New("kms: recipient key is not RSA")
	}
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, pol.DEK[:], []byte("kms-nitro-recipient-v1"))
	if err != nil {
		return controlplane.WrappedKeyEnvelope{}, fmt.Errorf("kms: encrypt for recipient: %w", err)
	}
	return controlplane.WrappedKeyEnvelope{
		ParticleID:             req.ParticleID,
		KeyARN:                 req.KeyARN,
		RecipientPubKeyHash:    controlplane.HashPublicKey(req.RecipientPubKey),
		CiphertextForRecipient: ct,
	}, nil
}

func generateEnclaveRecipientKey(t *testing.T) (*rsa.PrivateKey, []byte, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("x509.MarshalPKIXPublicKey: %v", err)
	}
	return priv, pubDER, controlplane.HashPublicKey(pubDER)
}

func unwrapKMSDEK(priv *rsa.PrivateKey, ciphertext []byte) ([32]byte, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, ciphertext, []byte("kms-nitro-recipient-v1"))
	if err != nil || len(plain) != 32 {
		return [32]byte{}, errors.New("recipient decrypt failed")
	}
	var out [32]byte
	copy(out[:], plain)
	return out, nil
}
