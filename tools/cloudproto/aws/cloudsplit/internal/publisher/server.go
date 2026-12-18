// Package publisher implements the Publisher and Key Issuer authority
// (cloudpublisher). It seals published vault revisions, verifies Nitro
// attestations and E2E identity commitments, wraps revision DEKs via KMS
// Decrypt(Recipient), signs pooled-guest handshake transcripts, and publishes
// issuer-verified assignments to DynamoDB. It holds NO browser OAuth
// credentials, NO Policy/DeliveryGate keys, and NO OpenAI secret.
package publisher

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const pendingHandshakeTTL = 5 * time.Minute

// EnvelopeAuthority abstracts KMS recipient attestation and wrapping per vault+revision.
type EnvelopeAuthority interface {
	RegisterRevision(ctx context.Context, vault, revision string, dek [32]byte) error
	Attest(ctx context.Context, vault, revision string, attestNonce, document, publicKey []byte) error
	Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error)
}

// ObjectUploader uploads sealed snapshot ciphertext to S3.
type ObjectUploader interface {
	PutCiphertext(ctx context.Context, s3Key string, ciphertext []byte) error
}

// Config configures the cloudpublisher / Key Issuer service.
type Config struct {
	Run                string
	BundleDigest       string
	InternalAuthSecret string
	WebhookHandler     http.Handler // optional GitHub /webhook handler

	IssuerPriv  ed25519.PrivateKey
	Assignments store.AssignmentStore
	Envelopes   EnvelopeAuthority
	Objects     ObjectUploader
	Clock       func() time.Time
}

type handshakeSessionKey struct {
	run        string
	vault      string
	revision   string
	lease      string
	generation uint64
	sessionID  string
}

type pendingHandshake struct {
	assignParams     readerwire.AssignParamsV2
	assignTranscript []byte
	attested         bool
	expectedNonce    [32]byte
	modelPublicKey   ed25519.PublicKey
	e2ePublicKey     []byte
	bundleDigest     string
	challengeSigned  bool
	challengeEnvHash [32]byte
	createdAt        time.Time
}

// Server serves /healthz, /webhook (when configured), and the internal Key Issuer
// RPC endpoints (/internal/issuer/sign-assign, attest, wrap, sign-challenge, sign-open).
type Server struct {
	cfg Config
	now func() time.Time

	mu        sync.Mutex
	revisions map[string]wire.PublishedRevision // vault -> latest published revision
	pending   map[handshakeSessionKey]*pendingHandshake
}

func New(cfg Config) (*Server, error) {
	if readerwire.ValidateLabel(cfg.Run) != nil || readerwire.ValidateToken(cfg.BundleDigest) != nil {
		return nil, errors.New("valid run and bundle_digest are required")
	}
	if len(cfg.IssuerPriv) != ed25519.PrivateKeySize {
		return nil, errors.New("issuer Ed25519 private key is required")
	}
	if cfg.Assignments == nil || cfg.Envelopes == nil || cfg.Objects == nil {
		return nil, errors.New("assignments, envelopes, and object uploader are required")
	}
	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}
	return &Server{
		cfg:       cfg,
		now:       clockFn,
		revisions: make(map[string]wire.PublishedRevision),
		pending:   make(map[handshakeSessionKey]*pendingHandshake),
	}, nil
}

// IssuerPublicKey returns the Ed25519 public key pinned into the Nitro EIF.
func (s *Server) IssuerPublicKey() ed25519.PublicKey {
	return s.cfg.IssuerPriv.Public().(ed25519.PublicKey)
}

// PublishRevision uploads an encrypted snapshot to S3, registers its KMS-wrapped
// DEK with EnvelopeAuthority, and records the published revision metadata.
func (s *Server) PublishRevision(ctx context.Context, vault, revision string, generation uint64, dek [32]byte, ciphertext []byte) (wire.PublishedRevision, error) {
	defer readerwire.ZeroBytes(dek[:])
	if readerwire.ValidateLabel(vault) != nil || readerwire.ValidateLabel(revision) != nil || generation == 0 || len(ciphertext) == 0 {
		return wire.PublishedRevision{}, wire.ErrInvalid
	}
	sum := sha256.Sum256(ciphertext)
	sumHex := hex.EncodeToString(sum[:])
	s3Key := fmt.Sprintf("objects/%s/%s-%s.sealed", vault, revision, sumHex[:16])

	if err := s.cfg.Objects.PutCiphertext(ctx, s3Key, ciphertext); err != nil {
		return wire.PublishedRevision{}, err
	}
	if err := s.cfg.Envelopes.RegisterRevision(ctx, vault, revision, dek); err != nil {
		return wire.PublishedRevision{}, err
	}
	rec := wire.PublishedRevision{
		Vault:            vault,
		Revision:         revision,
		Generation:       generation,
		S3Key:            s3Key,
		CiphertextSHA256: sumHex,
		CiphertextLen:    uint64(len(ciphertext)),
		UpdatedAtMS:      s.now().UnixMilli(),
	}
	if err := s.cfg.Assignments.PutRevision(ctx, rec); err != nil {
		return wire.PublishedRevision{}, err
	}
	s.mu.Lock()
	s.revisions[vault] = rec
	s.mu.Unlock()
	return rec, nil
}

// DirectKeyIssuer returns an in-process adapter implementing both
// readerclient.TranscriptSigner and router.KeyIssuerRPC (useful for tests).
func (s *Server) DirectKeyIssuer() *DirectIssuerAdapter {
	return &DirectIssuerAdapter{s: s}
}

type DirectIssuerAdapter struct {
	s *Server
}

func (d *DirectIssuerAdapter) SignAssign(ctx context.Context, p readerwire.AssignParamsV2) ([]byte, error) {
	return d.s.signAssign(ctx, p)
}

func (d *DirectIssuerAdapter) VerifyAndAttest(ctx context.Context, p readerclient.RemoteAttestParams) error {
	return d.s.verifyAndAttest(ctx, p)
}

func (d *DirectIssuerAdapter) SignChallenge(ctx context.Context, p readerwire.ChallengeParamsV2) ([]byte, error) {
	return d.s.signChallenge(ctx, p)
}

func (d *DirectIssuerAdapter) SignOpen(ctx context.Context, p readerwire.OpenParamsV2, _ readerclient.AttestedIdentity) ([]byte, error) {
	return d.s.signOpen(ctx, p)
}

func (d *DirectIssuerAdapter) SignModelTurnGrant(ctx context.Context, p readerwire.GrantParamsV2) ([]byte, error) {
	return d.s.signModelTurnGrant(ctx, p)
}

func (d *DirectIssuerAdapter) Attest(_ context.Context, _, _ string, _, _, _ []byte) error {
	return hosted.ErrDenied
}

func (d *DirectIssuerAdapter) Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error) {
	return d.s.cfg.Envelopes.Wrap(ctx, vault, revision, document, secret)
}

func sessionKeyFor(b readerwire.SessionBinding) handshakeSessionKey {
	return handshakeSessionKey{
		run:        b.Run,
		vault:      b.Vault,
		revision:   b.Revision,
		lease:      b.Lease,
		generation: b.Generation,
		sessionID:  b.SessionID,
	}
}

func (s *Server) prunePendingLocked(now time.Time) {
	cutoff := now.Add(-pendingHandshakeTTL)
	for k, v := range s.pending {
		if v.createdAt.Before(cutoff) {
			delete(s.pending, k)
		}
	}
}

func (s *Server) lookupRevision(ctx context.Context, vault string) (wire.PublishedRevision, error) {
	s.mu.Lock()
	if rev, ok := s.revisions[vault]; ok {
		s.mu.Unlock()
		return rev, nil
	}
	s.mu.Unlock()
	return s.cfg.Assignments.GetRevision(ctx, vault)
}

func (s *Server) signAssign(ctx context.Context, p readerwire.AssignParamsV2) ([]byte, error) {
	if p.Run != s.cfg.Run {
		return nil, hosted.ErrDenied
	}
	rev, err := s.lookupRevision(ctx, p.Vault)
	if err != nil || rev.Revision != p.Revision || rev.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	transcript := readerwire.AssignTranscriptV2(p)
	now := s.now()
	key := sessionKeyFor(p.SessionBinding)
	s.mu.Lock()
	s.prunePendingLocked(now)
	s.pending[key] = &pendingHandshake{
		assignParams:     p,
		assignTranscript: append([]byte(nil), transcript...),
		createdAt:        now,
	}
	s.mu.Unlock()
	return ed25519.Sign(s.cfg.IssuerPriv, transcript), nil
}

// verifyAndAttest independently verifies the guest's recipient public key
// fingerprint, pinned bundle digest, Ed25519 E2E identity commitment over the
// issuer's recorded OpAssign transcript, and Nitro hardware attestation bound
// to the issuer-recomputed ModelAttestNonceV2.
func (s *Server) verifyAndAttest(ctx context.Context, p readerclient.RemoteAttestParams) error {
	if p.SessionBinding.Run != s.cfg.Run || p.BundleDigest != s.cfg.BundleDigest {
		return hosted.ErrDenied
	}
	if len(p.ModelPublicKey) != ed25519.PublicKeySize ||
		len(p.E2EPublicKey) != readerwire.E2EP256PublicKeySize ||
		len(p.E2EAttestSignature) != ed25519.SignatureSize {
		return hosted.ErrDenied
	}
	if _, err := readerwire.ParseP256PublicKeyRaw(p.E2EPublicKey); err != nil {
		return hosted.ErrDenied
	}
	if err := readerwire.ValidateRSAPublicKeySPKI(p.PublicKey); err != nil {
		return hosted.ErrDenied
	}

	key := sessionKeyFor(p.SessionBinding)
	s.mu.Lock()
	st := s.pending[key]
	if st == nil || s.now().Sub(st.createdAt) > pendingHandshakeTTL {
		s.mu.Unlock()
		return hosted.ErrDenied
	}
	wantFP := st.assignParams.RecipientKeyHash
	assignTranscript := append([]byte(nil), st.assignTranscript...)
	s.mu.Unlock()

	gotFP := sha256.Sum256(p.PublicKey)
	if subtle.ConstantTimeCompare(gotFP[:], wantFP[:]) != 1 {
		return hosted.ErrDenied
	}
	commit := readerwire.E2EAttestCommitment(assignTranscript, p.E2EPublicKey, p.BundleDigest)
	if !ed25519.Verify(p.ModelPublicKey, commit[:], p.E2EAttestSignature) {
		return hosted.ErrDenied
	}
	expectedNonce := readerwire.ModelAttestNonceV2(assignTranscript, p.ModelPublicKey)
	if err := s.cfg.Envelopes.Attest(ctx, p.SessionBinding.Vault, p.SessionBinding.Revision, expectedNonce[:], p.Document, p.PublicKey); err != nil {
		return hosted.ErrDenied
	}

	s.mu.Lock()
	if cur := s.pending[key]; cur != nil && cur == st {
		cur.attested = true
		cur.expectedNonce = expectedNonce
		cur.modelPublicKey = append(ed25519.PublicKey(nil), p.ModelPublicKey...)
		cur.e2ePublicKey = append([]byte(nil), p.E2EPublicKey...)
		cur.bundleDigest = p.BundleDigest
	}
	s.mu.Unlock()
	return nil
}

func (s *Server) signChallenge(ctx context.Context, p readerwire.ChallengeParamsV2) ([]byte, error) {
	if p.Run != s.cfg.Run {
		return nil, hosted.ErrDenied
	}
	rev, err := s.lookupRevision(ctx, p.Vault)
	if err != nil || rev.Revision != p.Revision || rev.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	key := sessionKeyFor(p.SessionBinding)
	s.mu.Lock()
	st := s.pending[key]
	if st == nil || !st.attested ||
		st.assignParams.RecipientKeyHash != p.RecipientKeyHash ||
		st.assignParams.AssignmentChallenge != p.AssignmentChallenge ||
		st.expectedNonce != p.AttestNonce {
		s.mu.Unlock()
		return nil, hosted.ErrDenied
	}
	st.challengeSigned = true
	st.challengeEnvHash = p.ChallengeEnvelopeHash
	s.mu.Unlock()
	return ed25519.Sign(s.cfg.IssuerPriv, readerwire.ChallengeTranscriptV2(p)), nil
}

func (s *Server) signOpen(ctx context.Context, p readerwire.OpenParamsV2) ([]byte, error) {
	if p.Run != s.cfg.Run {
		return nil, hosted.ErrDenied
	}
	rev, err := s.lookupRevision(ctx, p.Vault)
	if err != nil || rev.Revision != p.Revision || rev.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	if hex.EncodeToString(p.CiphertextHash[:]) != rev.CiphertextSHA256 || p.CiphertextLen != rev.CiphertextLen {
		return nil, hosted.ErrDenied
	}

	key := sessionKeyFor(p.SessionBinding)
	s.mu.Lock()
	st := s.pending[key]
	if st == nil || !st.attested || !st.challengeSigned ||
		st.assignParams.RecipientKeyHash != p.RecipientKeyHash ||
		st.assignParams.AssignmentChallenge != p.AssignmentChallenge ||
		st.challengeEnvHash != p.ChallengeEnvelopeHash {
		s.mu.Unlock()
		return nil, hosted.ErrDenied
	}
	e2ePub := append([]byte(nil), st.e2ePublicKey...)
	modelPub := append(ed25519.PublicKey(nil), st.modelPublicKey...)
	bundleDigest := st.bundleDigest
	delete(s.pending, key)
	s.mu.Unlock()

	// Publish ONLY the issuer-verified attested identity BEFORE signing OpOpen.
	assign := wire.ActiveAssignment{
		Vault:          p.Vault,
		Revision:       p.Revision,
		Lease:          p.Lease,
		Generation:     p.Generation,
		BundleDigest:   bundleDigest,
		VMSignPub:      base64.StdEncoding.EncodeToString(e2ePub),
		ModelPublicKey: base64.StdEncoding.EncodeToString(modelPub),
		S3Key:          rev.S3Key,
		CiphertextHash: rev.CiphertextSHA256,
		UpdatedAtMS:    s.now().UnixMilli(),
	}
	if err := s.cfg.Assignments.PutAssignment(ctx, assign); err != nil {
		return nil, err
	}
	return ed25519.Sign(s.cfg.IssuerPriv, readerwire.OpenTranscriptV2(p)), nil
}

// signModelTurnGrant authorizes ONLY ActionModelTurn grants (never plaintext
// read/search/browse) bound to the currently active attested assignment.
func (s *Server) signModelTurnGrant(ctx context.Context, p readerwire.GrantParamsV2) ([]byte, error) {
	if p.Run != s.cfg.Run || p.Operation != readerwire.ActionModelTurn || p.Seq == 0 ||
		p.IssuedAtMS <= 0 || p.ExpiresAtMS <= p.IssuedAtMS ||
		p.ExpiresAtMS-p.IssuedAtMS > readerwire.MaxGrantTTL.Milliseconds() {
		return nil, hosted.ErrDenied
	}
	assign, err := s.cfg.Assignments.GetAssignment(ctx, p.Vault)
	if err != nil || assign.Vault != p.Vault || assign.Revision != p.Revision ||
		assign.Lease != p.Lease || assign.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	return ed25519.Sign(s.cfg.IssuerPriv, readerwire.GrantTranscriptV2(p)), nil
}
