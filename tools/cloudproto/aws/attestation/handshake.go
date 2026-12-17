package attestation

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"sync"
	"time"
)

// HandshakeAdapter matches tools/cloudproto/internal/hosted.Assignment's Attest and Wrap callbacks.
// Passing a nil challenge to Wrap releases the vault data key after proof-of-possession.
type HandshakeAdapter interface {
	Attest(ctx context.Context, nonce, document, publicKey []byte) error
	Wrap(ctx context.Context, document, challenge []byte) ([]byte, error)
}

var (
	_ HandshakeAdapter = (*VaultKeyIssuer)(nil)
	_ HandshakeAdapter = (*PooledRevisionIssuer)(nil)
)

// RecipientRegistry prevents a single RSA recipient key fingerprint from registering twice across handshakes.
type RecipientRegistry struct {
	mu   sync.Mutex
	used map[[sha256.Size]byte]struct{}
}

func NewRecipientRegistry() *RecipientRegistry {
	return &RecipientRegistry{used: make(map[[sha256.Size]byte]struct{})}
}

func (r *RecipientRegistry) Register(publicKey []byte) error {
	fp := sha256.Sum256(publicKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.used == nil {
		r.used = make(map[[sha256.Size]byte]struct{})
	}
	if _, exists := r.used[fp]; exists {
		return newAttestationError("repeated recipient registration")
	}
	r.used[fp] = struct{}{}
	return nil
}

type IssuerOptions struct {
	RootCert      *x509.Certificate
	Now           func() time.Time
	MaxAge        time.Duration
	MaxFutureSkew time.Duration
	Registry      *RecipientRegistry
}

type handshakeStage uint8

const (
	stageNew handshakeStage = iota
	stageChallenge
	stageRelease
	stageSpent
)

type handshakeGate struct {
	mu            sync.Mutex
	rootCert      *x509.Certificate
	nowFn         func() time.Time
	maxAge        time.Duration
	maxFutureSkew time.Duration
	registry      *RecipientRegistry

	stage     handshakeStage
	docSHA256 [sha256.Size]byte
	nonce     []byte
	publicKey []byte
	expires   time.Time
}

func newHandshakeGate(opts *IssuerOptions) (*handshakeGate, error) {
	maxAge := DefaultMaxAge
	maxFutureSkew := DefaultMaxFutureSkew
	var rootCert *x509.Certificate
	var nowFn func() time.Time
	var registry *RecipientRegistry

	if opts != nil {
		if opts.MaxAge < 0 || opts.MaxFutureSkew < 0 {
			return nil, newAttestationError("invalid attestation time bounds")
		}
		if opts.MaxAge > 0 {
			maxAge = opts.MaxAge
		}
		if opts.MaxFutureSkew > 0 {
			maxFutureSkew = opts.MaxFutureSkew
		}
		rootCert = opts.RootCert
		nowFn = opts.Now
		registry = opts.Registry
	}
	return &handshakeGate{
		rootCert:      rootCert,
		nowFn:         nowFn,
		maxAge:        maxAge,
		maxFutureSkew: maxFutureSkew,
		registry:      registry,
		stage:         stageNew,
	}, nil
}

func (g *handshakeGate) nowUTC() time.Time {
	if g.nowFn != nil {
		return g.nowFn().UTC()
	}
	return time.Now().UTC()
}

func (g *handshakeGate) verifyOpts(now time.Time) *VerifyOptions {
	return &VerifyOptions{
		RootCert:      g.rootCert,
		Now:           now,
		MaxAge:        g.maxAge,
		MaxFutureSkew: g.maxFutureSkew,
	}
}

func (g *handshakeGate) attest(
	nonce, document, publicKey []byte,
	verifyFn func(nonce, document, publicKey []byte, opts *VerifyOptions) (map[string]string, error),
) (map[string]string, error) {
	now := g.nowUTC()
	verified, err := verifyFn(nonce, document, publicKey, g.verifyOpts(now))
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stage != stageNew {
		return nil, newAttestationError("one issuer per guest handshake")
	}
	if g.registry != nil {
		if err := g.registry.Register(publicKey); err != nil {
			return nil, err
		}
	}
	g.docSHA256 = sha256.Sum256(document)
	g.nonce = append([]byte(nil), nonce...)
	g.publicKey = append([]byte(nil), publicKey...)
	g.expires = now.Add(g.maxAge)
	g.stage = stageChallenge
	return verified, nil
}

func (g *handshakeGate) wrap(
	ctx context.Context,
	document, challenge []byte,
	verifyFn func(nonce, document, publicKey []byte, opts *VerifyOptions) (map[string]string, error),
	wrapChallengeFn func(ctx context.Context, document, challenge []byte) ([]byte, error),
	wrapReleaseFn func(ctx context.Context, document []byte) ([]byte, error),
) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.nowUTC()
	isRelease := challenge == nil
	wantStage := stageChallenge
	if isRelease {
		wantStage = stageRelease
	}
	docDigest := sha256.Sum256(document)
	if len(document) == 0 ||
		subtle.ConstantTimeCompare(docDigest[:], g.docSHA256[:]) != 1 ||
		g.expires.IsZero() || !now.Before(g.expires) ||
		g.stage != wantStage {
		return nil, newAttestationError("document must pass attestation verification and stage checks")
	}

	// Any ambiguous KMS outcome burns this single-handshake issuer.
	g.stage = stageSpent
	if _, err := verifyFn(g.nonce, document, g.publicKey, g.verifyOpts(now)); err != nil {
		return nil, err
	}
	if isRelease {
		return wrapReleaseFn(ctx, document)
	}
	wrapped, err := wrapChallengeFn(ctx, document, challenge)
	if err != nil {
		return nil, err
	}
	g.stage = stageRelease
	return wrapped, nil
}

// VaultKeyIssuer adapts a legacy VaultKey to the single-handshake Attest/Wrap contract.
type VaultKeyIssuer struct {
	vaultKey *VaultKey
	gate     *handshakeGate
}

func NewVaultKeyIssuer(vaultKey *VaultKey, opts *IssuerOptions) (*VaultKeyIssuer, error) {
	if vaultKey == nil {
		return nil, newVaultKeyError("vaultKey must not be nil")
	}
	if vaultKey.State() != KeyStateActive || vaultKey.KeyARN() == "" {
		return nil, newVaultKeyError("vaultKey must be ACTIVE")
	}
	gate, err := newHandshakeGate(opts)
	if err != nil {
		return nil, err
	}
	return &VaultKeyIssuer{vaultKey: vaultKey, gate: gate}, nil
}

func (v *VaultKeyIssuer) verifyDoc(nonce, document, publicKey []byte, opts *VerifyOptions) (map[string]string, error) {
	measurements := v.vaultKey.Measurements()
	if err := Verify(nonce, document, publicKey, measurements, opts); err != nil {
		return nil, err
	}
	return measurements, nil
}

func (v *VaultKeyIssuer) Verify(nonce, document, publicKey []byte) (map[string]string, error) {
	return v.gate.attest(nonce, document, publicKey, v.verifyDoc)
}

func (v *VaultKeyIssuer) Attest(ctx context.Context, nonce, document, publicKey []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := v.Verify(nonce, document, publicKey)
	return err
}

func (v *VaultKeyIssuer) Wrap(ctx context.Context, document, challenge []byte) ([]byte, error) {
	return v.gate.wrap(
		ctx,
		document,
		challenge,
		v.verifyDoc,
		func(ctx context.Context, doc, secret []byte) ([]byte, error) {
			return v.vaultKey.Wrap(ctx, doc, secret)
		},
		func(ctx context.Context, doc []byte) ([]byte, error) {
			return v.vaultKey.Wrap(ctx, doc, nil)
		},
	)
}

// PooledRevisionIssuer adapts a PooledVaultKey and WrappedRevisionDEK to the Attest/Wrap contract.
type PooledRevisionIssuer struct {
	vaultKey   *PooledVaultKey
	revision   string
	wrappedDEK WrappedRevisionDEK
	gate       *handshakeGate
}

func NewPooledRevisionIssuer(
	vaultKey *PooledVaultKey,
	revision string,
	wrappedDEK WrappedRevisionDEK,
	opts *IssuerOptions,
) (*PooledRevisionIssuer, error) {
	if vaultKey == nil {
		return nil, newVaultKeyError("vaultKey must not be nil")
	}
	vaultKey.mu.Lock()
	active := vaultKey.state == KeyStateActive && vaultKey.keyARN != ""
	var resolveErr error
	if active {
		_, resolveErr = vaultKey.resolveWrappedDEKBlobLocked(revision, &wrappedDEK, nil)
	}
	vaultKey.mu.Unlock()
	if !active {
		return nil, newVaultKeyError("vaultKey must be ACTIVE")
	}
	if resolveErr != nil {
		return nil, resolveErr
	}
	gate, err := newHandshakeGate(opts)
	if err != nil {
		return nil, err
	}
	return &PooledRevisionIssuer{
		vaultKey: vaultKey,
		revision: revision,
		wrappedDEK: WrappedRevisionDEK{
			Run:            wrappedDEK.Run,
			Vault:          wrappedDEK.Vault,
			Revision:       wrappedDEK.Revision,
			KeyARN:         wrappedDEK.KeyARN,
			CiphertextBlob: append([]byte(nil), wrappedDEK.CiphertextBlob...),
		},
		gate: gate,
	}, nil
}

func (p *PooledRevisionIssuer) verifyDoc(nonce, document, publicKey []byte, opts *VerifyOptions) (map[string]string, error) {
	return VerifyPooled(nonce, document, publicKey, p.vaultKey.run, p.vaultKey.vault, p.vaultKey.pcr0, p.vaultKey.extraMeasurements, opts)
}

func (p *PooledRevisionIssuer) Verify(nonce, document, publicKey []byte) (map[string]string, error) {
	return p.gate.attest(nonce, document, publicKey, p.verifyDoc)
}

func (p *PooledRevisionIssuer) Attest(ctx context.Context, nonce, document, publicKey []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := p.Verify(nonce, document, publicKey)
	return err
}

func (p *PooledRevisionIssuer) Wrap(ctx context.Context, document, challenge []byte) ([]byte, error) {
	return p.gate.wrap(
		ctx,
		document,
		challenge,
		p.verifyDoc,
		func(ctx context.Context, doc, secret []byte) ([]byte, error) {
			return p.vaultKey.WrapSessionSecret(ctx, p.revision, secret, doc)
		},
		func(ctx context.Context, doc []byte) ([]byte, error) {
			return p.vaultKey.WrapRevisionDEK(ctx, p.revision, p.wrappedDEK, doc)
		},
	)
}
